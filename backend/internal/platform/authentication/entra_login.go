package authentication

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode"

	"github.com/jackc/pgx/v5"

	"github.com/MagicalWig34653/turaco/backend/internal/platform/audit"
	"github.com/MagicalWig34653/turaco/backend/internal/platform/httpx"
)

// Sign-in with Microsoft Entra ID (ADR-0035, slice E-A). The protocol work (authorization URL, code exchange, ID
// token validation) is behind OIDCProvider (integrations/entra); this file owns the browser flow: server-side
// transaction, browser binding, throttling, identity mapping, session creation and uniform audited failures. The
// identity key is tenant id + object id; an email address never links or creates a User.

const (
	methodEntra = "entra"

	// oidcTransactionTTL is how long a started sign-in may be completed.
	oidcTransactionTTL = 10 * time.Minute
	// maxPendingOIDCTransactions bounds the table against start floods.
	maxPendingOIDCTransactions = 20000
	maxReturnToBytes           = 512

	entraFailedCode      = "entra_failed"
	entraNotLinkedCode   = "entra_not_linked"
	entraUnavailableCode = "entra_unavailable"
	entraThrottledCode   = "entra_throttled"
	// loginPagePath is where failures go; the page shows a generic message for the code.
	loginPagePath = "/login"
)

var (
	// ErrOIDCInvalid is returned for any token, state or exchange problem (the details are never shown to the user).
	ErrOIDCInvalid = errors.New("authentication: oidc sign-in invalid")
	// ErrOIDCTenantNotAllowed is returned when the tenant is not allowed.
	ErrOIDCTenantNotAllowed = errors.New("authentication: oidc tenant not allowed")
	// ErrOIDCGuestRefused is returned for B2B guests while guests are refused.
	ErrOIDCGuestRefused = errors.New("authentication: oidc guest refused")
	// ErrOIDCUnavailable is returned when the identity provider cannot be reached or its keys cannot be fetched.
	ErrOIDCUnavailable = errors.New("authentication: oidc provider unavailable")

	// ErrAnchorNoMatch: no active directory-synchronized User has the source anchor (the person may be provisioned).
	ErrAnchorNoMatch = errors.New("authentication: no user matches the source anchor")
	// ErrAnchorRefused: the anchor names exactly one User that cannot be linked (inactive, not an employee, not
	// directory-owned, already has an identity of the tenant or the identity is taken). Provisioning does not follow.
	ErrAnchorRefused = errors.New("authentication: the matched user cannot be linked")
	// ErrAnchorAmbiguous: more than one User matches the anchor. Nothing is linked and nothing is provisioned.
	ErrAnchorAmbiguous = errors.New("authentication: the source anchor matches more than one user")
	// ErrProvisionEmailConflict: a User already has the primary email address; never a link by email.
	ErrProvisionEmailConflict = errors.New("authentication: a user already has this email address")
	// ErrProvisionRefused: the profile in the token cannot be used to create a User (missing or unusable name or email).
	ErrProvisionRefused = errors.New("authentication: the token profile cannot create a user")
)

// VerifiedIdentity is what a validated ID token proves. TenantID and ObjectID are lower-case GUIDs.
type VerifiedIdentity struct {
	TenantID    string
	ObjectID    string
	Guest       bool
	DisplayName string
	Email       string
	// SourceAnchor is the objectGUID (canonical lower-case text) decoded from Graph onPremisesImmutableId. It is set
	// only for a non-guest member of the home tenant with onPremisesSyncEnabled=true and only when the hybrid match is
	// configured; otherwise it is empty.
	SourceAnchor string
	// MemberConfirmed is true only when the token affirmatively identifies a member of the tenant (optional claim
	// acct = 0 and no foreign idp). Provisioning requires it, because the guest claims are optional and a guest
	// token without them is indistinguishable from a member token.
	MemberConfirmed bool
	AMR             []string
	ACRs            []string
	AuthTime        *time.Time
}

// OIDCProvider is the identity provider side of the flow.
type OIDCProvider interface {
	// AuthorizeURL returns the authorization endpoint URL for the transaction values.
	AuthorizeURL(state, nonce, codeChallenge string) string
	// Exchange trades the code for tokens and validates the ID token against nonce. It returns one of the
	// ErrOIDC* sentinels on failure.
	Exchange(ctx context.Context, code, codeVerifier, nonce string) (VerifiedIdentity, error)
}

// EntraIdentityDirectory maps a verified identity to a User. It matches tenant id + object id only.
type EntraIdentityDirectory interface {
	FindEntraUser(ctx context.Context, tenantID, objectID string) (userID string, found bool, err error)
}

// EntraLinkLocker is an optional capability of the identity directory: it locks the exact identity link inside
// the session-creation transaction (FOR SHARE), so an administrator unlinking at the same moment either waits for
// the new session, which the unlink then revokes, or the sign-in sees the link gone. Without it a link removed
// between the lookup and the session creation could still produce a session.
type EntraLinkLocker interface {
	LockEntraLink(ctx context.Context, tx pgx.Tx, userID, tenantID, objectID string) (bool, error)
}

// errEntraLinkGone aborts session creation when the identity link no longer exists.
var errEntraLinkGone = errors.New("authentication: entra identity link removed during sign-in")

// EntraAnchorLinker links an Entra identity to the User that directory synchronization created for the same
// objectGUID (hybrid match, ADR-0035 point 3). It links in one transaction and audits `via: source_anchor`; it
// returns ErrAnchorNoMatch, ErrAnchorRefused or ErrAnchorAmbiguous and never matches by email, UPN or name.
type EntraAnchorLinker interface {
	LinkBySourceAnchor(ctx context.Context, tenantID, objectID, anchor, correlationID string) (userID string, err error)
}

// EntraProvisioner creates an internal employee (no roles, no teams) for a first Entra sign-in when the runtime
// setting auth.entra_provisioning is auto_employee. It returns ErrProvisionEmailConflict or ErrProvisionRefused.
type EntraProvisioner interface {
	ProvisionEmployee(ctx context.Context, tenantID, objectID, displayName, email, correlationID string) (userID string, err error)
}

// EntraProvisioningAuto is the value of the setting auth.entra_provisioning that enables provisioning.
const EntraProvisioningAuto = "auto_employee"

// EntraLoginDeps enables the Entra endpoints in LoginDeps.
type EntraLoginDeps struct {
	Provider   OIDCProvider
	Identities EntraIdentityDirectory
	// HomeTenantID is ENTRA_TENANT_ID. The hybrid match and the provisioning apply to this tenant only.
	HomeTenantID string
	// Anchors enables the hybrid source-anchor match (ENTRA_LINK_DIRECTORY_PROVIDER_KEY); nil disables it.
	Anchors EntraAnchorLinker
	// Provisioner and Provisioning enable automatic provisioning: Provisioning returns the setting value and
	// anything other than EntraProvisioningAuto keeps the default (link_only).
	Provisioner  EntraProvisioner
	Provisioning func(ctx context.Context) string
	// SessionMaxAge caps the absolute lifetime of an Entra session (ENTRA_SESSION_MAX_AGE).
	SessionMaxAge time.Duration
	// SessionCap, when set, returns the administration setting; the smaller positive value wins.
	SessionCap        func(ctx context.Context) time.Duration
	StepUpMaxAge      time.Duration
	StepUpAuthContext string
}

// RecentEntraMFA requires both an MFA claim and a recent, independently reported authentication time.
func RecentEntraMFA(amr, acrs []string, authTime *time.Time, contextValue string, maxAge time.Duration, now time.Time) bool {
	if authTime == nil || maxAge <= 0 || authTime.After(now) || now.Sub(*authTime) > maxAge {
		return false
	}
	for _, method := range amr {
		if method == "mfa" {
			return true
		}
	}
	if contextValue != "" {
		for _, value := range acrs {
			if value == contextValue {
				return true
			}
		}
	}
	return false
}

func (h *loginHandler) entraEnabled() bool {
	return h.entra != nil && h.entra.Provider != nil && h.entra.Identities != nil
}

func oidcBindingCookieName(secure bool) string {
	if secure {
		return "__Host-turaco_oidc"
	}
	return "turaco_oidc"
}

func randomURLToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

func sha256Bytes(s string) []byte {
	sum := sha256.Sum256([]byte(s))
	return sum[:]
}

// safeReturnTo accepts only a relative in-app path (open-redirect guard).
func safeReturnTo(raw string) string {
	if raw == "" || len(raw) > maxReturnToBytes || raw[0] != '/' || strings.HasPrefix(raw, "//") || strings.Contains(raw, `\`) {
		return "/"
	}
	for _, r := range raw {
		if unicode.IsControl(r) {
			return "/"
		}
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "" || u.Host != "" || u.User != nil {
		return "/"
	}
	return raw
}

func entraStartKey(ip string) string {
	return "ip:entra-start/" + strings.TrimPrefix(ClientKey(ip), "ip:")
}

// reserveEntra is reserve for the Entra endpoints. The browser navigates to them, so a throttled request goes to
// the sign-in page instead of getting a JSON error.
func (h *loginHandler) reserveEntra(w http.ResponseWriter, r *http.Request, a attempt, key string) bool {
	return h.reserveOr(w, r, a, key, true, func() {
		http.Redirect(w, r, loginPagePath+"?error="+entraThrottledCode, http.StatusFound)
	})
}

// refundEntra gives a successful sign-in its start and callback attempts back: many people share one address,
// so only sign-ins that do not complete use up the client budget.
func (h *loginHandler) refundEntra(w http.ResponseWriter, r *http.Request, a attempt) {
	ctx := context.WithoutCancel(r.Context())
	for _, key := range []string{entraStartKey(a.ip), a.ipKey} {
		if err := h.throttle.Refund(ctx, key); err != nil {
			h.logger.ErrorContext(ctx, "refund login throttle failed", "request_id", httpx.RequestID(w), "error", err)
		}
	}
}

func (h *loginHandler) entraStart(w http.ResponseWriter, r *http.Request) {
	if !h.entraEnabled() {
		httpx.WriteError(w, http.StatusNotFound, "auth.method_unavailable", "This login method is not available.")
		return
	}
	// Starts have their own client budget, taken before any database work: an anonymous caller must not be able
	// to fill the table of pending transactions and lock everyone out.
	a := h.begin(r)
	if !h.reserveEntra(w, r, a, entraStartKey(a.ip)) {
		return
	}
	state, err1 := randomURLToken()
	nonce, err2 := randomURLToken()
	verifier, err3 := randomURLToken()
	binding, err4 := randomURLToken()
	if err := errors.Join(err1, err2, err3, err4); err != nil {
		writeInternal(h.logger, w, r, err)
		return
	}
	returnTo := safeReturnTo(r.URL.Query().Get("returnTo"))
	shared := r.URL.Query().Get("shared") == "1"
	var stepSession Session
	var stepHash []byte
	stepUp := r.URL.Query().Get("stepUp") == "1"
	if stepUp {
		token, valid := tokenFromRequest(r, h.cfg.SecureCookie)
		if !valid {
			httpx.WriteError(w, http.StatusUnauthorized, "platform.unauthenticated", "Authentication is required.")
			return
		}
		stepSession, err1 = h.sessions.Authenticate(r.Context(), token)
		if err1 != nil || stepSession.AuthMethod != methodEntra {
			httpx.WriteError(w, http.StatusUnauthorized, "platform.unauthenticated", "Authentication is required.")
			return
		}
		stepHash = HashToken(token)
	}
	ok, err := h.createOIDCTransaction(r.Context(), sha256Bytes(state), sha256Bytes(binding), nonce, verifier, returnTo, shared, stepSession.ID, stepHash)
	if err != nil {
		writeInternal(h.logger, w, r, err)
		return
	}
	if !ok {
		w.Header().Set("Retry-After", "30")
		httpx.WriteError(w, http.StatusServiceUnavailable, "auth.temporarily_unavailable", "Login is temporarily unavailable. Try again.")
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name: oidcBindingCookieName(h.cfg.SecureCookie), Value: binding, Path: "/", MaxAge: int(oidcTransactionTTL.Seconds()),
		HttpOnly: true, Secure: h.cfg.SecureCookie, SameSite: http.SameSiteLaxMode,
	})
	challenge := base64.RawURLEncoding.EncodeToString(sha256Bytes(verifier))
	authorizeURL := h.entra.Provider.AuthorizeURL(state, nonce, challenge)
	if stepUp {
		if provider, ok := h.entra.Provider.(interface {
			StepUpAuthorizeURL(string, string, string) string
		}); ok {
			authorizeURL = provider.StepUpAuthorizeURL(state, nonce, challenge)
		} else {
			httpx.WriteError(w, http.StatusServiceUnavailable, "auth.method_unavailable", "Step-up is not available.")
			return
		}
	}
	http.Redirect(w, r, authorizeURL, http.StatusFound)
}

func (h *loginHandler) entraCallback(w http.ResponseWriter, r *http.Request) {
	if !h.entraEnabled() {
		httpx.WriteError(w, http.StatusNotFound, "auth.method_unavailable", "This login method is not available.")
		return
	}
	a := h.begin(r)
	// The callback has its own client budget (like Kerberos) and is reserved before any database or network work.
	a.ipKey = "ip:entra/" + strings.TrimPrefix(a.ipKey, "ip:")
	if !h.reserveEntra(w, r, a, a.ipKey) {
		return
	}
	q := r.URL.Query()
	state, code := q.Get("state"), q.Get("code")
	clearBinding := func() {
		http.SetCookie(w, &http.Cookie{Name: oidcBindingCookieName(h.cfg.SecureCookie), Value: "", Path: "/", MaxAge: -1,
			HttpOnly: true, Secure: h.cfg.SecureCookie, SameSite: http.SameSiteLaxMode})
	}
	// Cleared before anything is written: cookies set after the response header are lost.
	clearBinding()
	if len(state) == 0 || len(state) > 128 {
		h.entraFailure(w, r, a, "", "state_mismatch", entraFailedCode)
		return
	}
	// The transaction is consumed first, so a replayed or failed callback can never be retried.
	tx, found, err := h.consumeOIDCTransaction(r.Context(), sha256Bytes(state))
	if err != nil {
		writeInternal(h.logger, w, r, err)
		return
	}
	cookie, cerr := r.Cookie(oidcBindingCookieName(h.cfg.SecureCookie))
	if !found || cerr != nil || subtle.ConstantTimeCompare(sha256Bytes(cookie.Value), tx.bindingHash) != 1 {
		if found && tx.stepSessionID != "" {
			h.entraStepFailure(w, r, a, tx.stepSessionID, "state_mismatch")
		} else {
			h.entraFailure(w, r, a, "", "state_mismatch", entraFailedCode)
		}
		return
	}
	fail := func(reason, code string) {
		if tx.stepSessionID != "" {
			h.entraStepFailure(w, r, a, tx.stepSessionID, reason)
		} else {
			h.entraFailure(w, r, a, "", reason, code)
		}
	}
	if q.Get("error") != "" || code == "" || len(code) > 4096 {
		fail("provider_error", entraFailedCode)
		return
	}
	ident, err := h.entra.Provider.Exchange(r.Context(), code, tx.verifier, tx.nonce)
	switch {
	case err == nil:
	case errors.Is(err, ErrOIDCTenantNotAllowed):
		fail("tenant_not_allowed", entraFailedCode)
		return
	case errors.Is(err, ErrOIDCGuestRefused):
		fail("guest_refused", entraFailedCode)
		return
	case errors.Is(err, ErrOIDCUnavailable):
		fail("provider_unavailable", entraUnavailableCode)
		return
	default:
		fail("invalid_token", entraFailedCode)
		return
	}
	if ident.Guest {
		fail("guest_refused", entraFailedCode)
		return
	}
	if tx.stepSessionID != "" {
		h.entraStepUp(w, r, a, tx, ident)
		return
	}
	userID, linked, err := h.entra.Identities.FindEntraUser(r.Context(), ident.TenantID, ident.ObjectID)
	if err != nil {
		writeInternal(h.logger, w, r, err)
		return
	}
	if !linked {
		var reason string
		userID, reason, err = h.resolveUnlinkedEntra(r.Context(), ident, httpx.RequestID(w))
		if err != nil {
			writeInternal(h.logger, w, r, err)
			return
		}
		if userID == "" {
			h.entraFailure(w, r, a, "", reason, entraNotLinkedCode)
			return
		}
	}
	lifetime := h.entra.SessionMaxAge
	if h.entra.SessionCap != nil {
		if c := h.entra.SessionCap(r.Context()); c > 0 && (lifetime <= 0 || c < lifetime) {
			lifetime = c
		}
	}
	txShared := tx.shared
	session := LoginSession{UserID: userID, AuthMethod: methodEntra, CorrelationID: httpx.RequestID(w), Locker: h.users, MaxLifetime: lifetime}
	locker, hasLocker := h.entra.Identities.(EntraLinkLocker)
	session.AfterCreate = func(ctx context.Context, tx pgx.Tx, created Session) error {
		if hasLocker {
			held, err := locker.LockEntraLink(ctx, tx, userID, ident.TenantID, ident.ObjectID)
			if err != nil {
				return err
			}
			if !held {
				return errEntraLinkGone
			}
		}
		var assuranceAt *time.Time
		if RecentEntraMFA(ident.AMR, ident.ACRs, ident.AuthTime, h.entra.StepUpAuthContext, h.entraStepUpMaxAge(), h.now()) {
			assuranceAt = ident.AuthTime
		}
		if _, err := tx.Exec(ctx, `UPDATE platform.sessions SET entra_tenant_id=$2, entra_object_id=$3, entra_amr=$4, entra_acrs=$5, entra_auth_time=$6, assurance_at=$7 WHERE id=$1::uuid`, created.ID, ident.TenantID, ident.ObjectID, append([]string{}, ident.AMR...), append([]string{}, ident.ACRs...), ident.AuthTime, assuranceAt); err != nil {
			return err
		}
		if tx2 := tx; txShared {
			// The sign-in page said "shared computer": logging out ends the Entra session too.
			_, err := tx2.Exec(ctx, `UPDATE platform.sessions SET shared_workstation = true WHERE id = $1::uuid`, created.ID)
			return err
		}
		return nil
	}
	sessionToken, sess, err := h.createSession(r, session)
	switch {
	case errors.Is(err, errEntraLinkGone):
		h.entraFailure(w, r, a, userID, "link_removed", entraNotLinkedCode)
		return
	case errors.Is(err, ErrUserInactive):
		h.entraFailure(w, r, a, userID, "user_inactive", entraFailedCode)
		return
	case errors.Is(err, ErrTemporarilyUnavailable):
		h.unavailable(w, r)
		return
	case err != nil:
		writeInternal(h.logger, w, r, err)
		return
	}
	h.refundEntra(w, r, a)
	// Idle expiry slides on authenticated requests and is enforced by the session service.
	SetCookie(w, sessionToken, sess.AbsoluteExpiresAt, h.cfg.SecureCookie)
	http.Redirect(w, r, tx.returnTo, http.StatusFound)
}

func (h *loginHandler) entraStepUpMaxAge() time.Duration {
	if h.entra.StepUpMaxAge > 0 {
		return h.entra.StepUpMaxAge
	}
	return 15 * time.Minute
}

// entraStepUp updates only the session that initiated the transaction. The cookie is never exchanged for a new
// principal and a changed, expired or revoked session cannot be upgraded.
func (h *loginHandler) entraStepUp(w http.ResponseWriter, r *http.Request, a attempt, flow oidcTransaction, ident VerifiedIdentity) {
	token, ok := tokenFromRequest(r, h.cfg.SecureCookie)
	fresh := RecentEntraMFA(ident.AMR, ident.ACRs, ident.AuthTime, h.entra.StepUpAuthContext, h.entraStepUpMaxAge(), h.now()) && ident.AuthTime != nil && !ident.AuthTime.Before(flow.createdAt.Add(-30*time.Second))
	if !ok || !fresh || subtle.ConstantTimeCompare(HashToken(token), flow.stepTokenHash) != 1 {
		h.entraStepFailure(w, r, a, flow.stepSessionID, "assurance_missing")
		return
	}
	ctx := r.Context()
	var updated bool
	err := pgx.BeginFunc(ctx, h.pool, func(tx pgx.Tx) error {
		var userID string
		err := tx.QueryRow(ctx, `UPDATE platform.sessions SET entra_amr=$3, entra_acrs=$4, entra_auth_time=$5, assurance_at=$5
			WHERE id=$1::uuid AND token_hash=$2 AND auth_method='entra' AND entra_tenant_id=$6 AND entra_object_id=$7
			AND (assurance_at IS NULL OR assurance_at <= $5)
			AND revoked_at IS NULL AND idle_expires_at > now() AND absolute_expires_at > now()
			RETURNING user_id::text`, flow.stepSessionID, flow.stepTokenHash, append([]string{}, ident.AMR...), append([]string{}, ident.ACRs...), ident.AuthTime, ident.TenantID, ident.ObjectID).Scan(&userID)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		updated = true
		return audit.Record(ctx, tx, audit.Change{Action: "auth.entra.step_up_succeeded", TargetType: "session", TargetID: flow.stepSessionID,
			Actor: audit.UserActor(userID), CorrelationID: httpx.RequestID(w), Metadata: map[string]any{"authTime": ident.AuthTime}})
	})
	if err != nil {
		writeInternal(h.logger, w, r, err)
		return
	}
	if !updated {
		h.entraStepFailure(w, r, a, flow.stepSessionID, "session_changed")
		return
	}
	h.refundEntra(w, r, a)
	http.Redirect(w, r, flow.returnTo, http.StatusFound)
}

func (h *loginHandler) entraStepFailure(w http.ResponseWriter, r *http.Request, a attempt, sessionID, reason string) {
	ctx := context.WithoutCancel(r.Context())
	if err := pgx.BeginFunc(ctx, h.pool, func(tx pgx.Tx) error {
		return audit.Record(ctx, tx, audit.Change{Action: "auth.entra.step_up_failed", TargetType: "session", TargetID: sessionID,
			Actor: audit.SystemActor("login"), CorrelationID: httpx.RequestID(w), Metadata: map[string]any{"reason": reason, "clientIp": a.ip}})
	}); err != nil {
		h.logger.ErrorContext(ctx, "audit step-up failure failed", "error", err)
	}
	http.Redirect(w, r, safeReturnTo("/login?error=entra_failed"), http.StatusFound)
}

// resolveUnlinkedEntra applies steps 2 and 3 of the identity resolution (ADR-0035 point 3) to an identity without a
// link: the hybrid source-anchor match, then provisioning. It returns the User id, or an empty id and the audit reason.
// The email address is never used to find or link a User.
func (h *loginHandler) resolveUnlinkedEntra(ctx context.Context, ident VerifiedIdentity, correlationID string) (string, string, error) {
	d := h.entra
	home := d.HomeTenantID != "" && ident.TenantID == d.HomeTenantID && !ident.Guest
	if home && d.Anchors != nil && ident.SourceAnchor != "" {
		id, err := d.Anchors.LinkBySourceAnchor(ctx, ident.TenantID, ident.ObjectID, ident.SourceAnchor, correlationID)
		switch {
		case err == nil:
			return id, "", nil
		case errors.Is(err, ErrAnchorAmbiguous):
			return "", "source_anchor_ambiguous", nil
		case errors.Is(err, ErrAnchorRefused):
			return "", "source_anchor_refused", nil
		case errors.Is(err, ErrAnchorNoMatch):
			// The person is not synchronized from the directory: provisioning may still apply.
		default:
			return "", "", err
		}
	}
	if !home || !ident.MemberConfirmed || d.Provisioner == nil || d.Provisioning == nil || d.Provisioning(ctx) != EntraProvisioningAuto {
		return "", "not_linked", nil
	}
	id, err := d.Provisioner.ProvisionEmployee(ctx, ident.TenantID, ident.ObjectID, ident.DisplayName, ident.Email, correlationID)
	switch {
	case err == nil:
		return id, "", nil
	case errors.Is(err, ErrProvisionEmailConflict):
		return "", "email_conflict", nil
	case errors.Is(err, ErrProvisionRefused):
		return "", "provisioning_refused", nil
	default:
		return "", "", err
	}
}

// entraFailure audits the failure (never claims, codes or tokens), waits the minimum response time and sends the
// browser back to the login page with a generic code.
func (h *loginHandler) entraFailure(w http.ResponseWriter, r *http.Request, a attempt, userID, reason, code string) {
	ctx := context.WithoutCancel(r.Context())
	targetType, targetID := "login", "unknown"
	if userID != "" {
		targetType, targetID = "user", userID
	}
	err := pgx.BeginFunc(ctx, h.pool, func(tx pgx.Tx) error {
		return audit.Record(ctx, tx, audit.Change{
			Action: "auth.login.failed", TargetType: targetType, TargetID: targetID,
			Actor: audit.SystemActor("login"), CorrelationID: httpx.RequestID(w),
			Metadata: map[string]any{"method": methodEntra, "reason": reason, "clientIp": a.ip},
		})
	})
	if err != nil {
		h.logger.ErrorContext(ctx, "audit login failure failed", "request_id", httpx.RequestID(w), "error", err)
	}
	if rest := h.cfg.MinFailureTime - h.now().Sub(a.start); rest > 0 {
		h.sleep(r.Context(), rest)
	}
	http.Redirect(w, r, loginPagePath+"?error="+url.QueryEscape(code), http.StatusFound)
}

type oidcTransaction struct {
	bindingHash   []byte
	nonce         string
	verifier      string
	returnTo      string
	shared        bool
	stepSessionID string
	stepTokenHash []byte
	createdAt     time.Time
}

// createOIDCTransaction stores a new transaction after pruning expired ones. It returns false when too many are
// pending (a flood), without storing anything.
func (h *loginHandler) createOIDCTransaction(ctx context.Context, stateHash, bindingHash []byte, nonce, verifier, returnTo string, shared bool, stepSessionID string, stepTokenHash []byte) (bool, error) {
	var stored bool
	err := pgx.BeginFunc(ctx, h.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `DELETE FROM platform.oidc_login_transactions WHERE created_at < now() - $1::interval`,
			(oidcTransactionTTL + time.Minute).String()); err != nil {
			return err
		}
		var pending int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM platform.oidc_login_transactions`).Scan(&pending); err != nil {
			return err
		}
		if pending >= maxPendingOIDCTransactions {
			return nil
		}
		if _, err := tx.Exec(ctx, `INSERT INTO platform.oidc_login_transactions (state_hash, binding_hash, nonce, code_verifier, return_to, shared, step_up_session_id, step_up_token_hash)
			VALUES ($1, $2, $3, $4, $5, $6, nullif($7,'')::uuid, $8)`, stateHash, bindingHash, nonce, verifier, returnTo, shared, stepSessionID, stepTokenHash); err != nil {
			return err
		}
		stored = true
		return nil
	})
	return stored, err
}

// consumeOIDCTransaction deletes and returns the transaction (single use). A transaction older than the TTL counts as not found.
func (h *loginHandler) consumeOIDCTransaction(ctx context.Context, stateHash []byte) (oidcTransaction, bool, error) {
	var t oidcTransaction
	var created time.Time
	err := h.pool.QueryRow(ctx, `DELETE FROM platform.oidc_login_transactions WHERE state_hash = $1
		RETURNING binding_hash, nonce, code_verifier, return_to, shared, coalesce(step_up_session_id::text,''), step_up_token_hash, created_at`, stateHash).Scan(&t.bindingHash, &t.nonce, &t.verifier, &t.returnTo, &t.shared, &t.stepSessionID, &t.stepTokenHash, &created)
	if errors.Is(err, pgx.ErrNoRows) {
		return oidcTransaction{}, false, nil
	}
	if err != nil {
		return oidcTransaction{}, false, err
	}
	if h.now().Sub(created) > oidcTransactionTTL {
		return oidcTransaction{}, false, nil
	}
	t.createdAt = created
	return t, true, nil
}
