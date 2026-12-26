package roles

import (
	"context"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/MagicalWig34653/turaco/backend/internal/platform/audit"
	"github.com/MagicalWig34653/turaco/backend/internal/platform/jobs"
	"github.com/MagicalWig34653/turaco/backend/internal/platform/uuidcheck"
)

// Access reads (F14 section 2.3): effective permissions of a User with grant paths, holders of a permission and
// effective members of a role. They reveal who can do what, so the transport requires an elevated permission.

// EffectivePermissions is Explain plus the separation-of-duties warnings of the User.
type EffectivePermissions struct {
	Explanation
	Warnings []SoDRule
}

// EffectivePermissionsOf explains userID. A platform administrator holds everything by design and gets no
// separation-of-duties warnings. Warnings are computed over the union of global and Location-scoped holdings (F16
// open question 13, conservative).
func (s *Service) EffectivePermissionsOf(ctx context.Context, userID string) (EffectivePermissions, error) {
	if !uuidcheck.Valid(userID) {
		return EffectivePermissions{}, ErrNotFound
	}
	if ok, err := s.subjects.UserExists(ctx, userID); err != nil {
		return EffectivePermissions{}, fmt.Errorf("check user: %w", err)
	} else if !ok {
		return EffectivePermissions{}, ErrNotFound
	}
	ex, err := s.eval.Explain(ctx, userID)
	if err != nil {
		return EffectivePermissions{}, err
	}
	out := EffectivePermissions{Explanation: ex}
	if !slices.ContainsFunc(ex.Roles, func(r RoleGrant) bool { return r.BuiltInAdmin }) {
		set := map[string]struct{}{}
		for _, p := range ex.Permissions {
			set[p.Name] = struct{}{}
		}
		for _, p := range ex.Scoped {
			set[p.Name] = struct{}{}
		}
		out.Warnings = Violations(set)
	}
	return out, nil
}

// Holder is one assignment that grants a permission.
type Holder struct {
	AssignmentID       string
	RoleID             string
	RoleKey            string
	RoleName           string
	BuiltInAdmin       bool
	SubjectType        string
	SubjectID          string
	SubjectDisplayName string
	ExpiresAt          *time.Time
	// Scope is ScopeGlobal or ScopeLocation; ScopeLocationID is the root Location of a scoped assignment.
	Scope           string
	ScopeLocationID string
}

// HolderPage is one page of holders.
type HolderPage struct {
	Items      []Holder
	NextCursor string
}

// Holders lists the active assignments whose role grants the permission: Users directly and Directory Groups
// (their members are listed with the group). Newest first. Global assignments always count; Location-scoped ones
// only for a scopable permission (otherwise the permission is inert there). With locationID, only holders whose scope
// covers that Location are listed: global holders and scoped assignments at the Location or one of its ancestors
// (F16 design L11).
func (s *Service) Holders(ctx context.Context, permission, locationID string, page Page) (HolderPage, error) {
	if _, ok := registryRisk()[permission]; !ok {
		return HolderPage{}, &UnknownPermissionError{Names: []string{permission}}
	}
	page = page.Normalize()
	args := []any{permission}
	scopeCond := "a.scope = 'global'"
	if s.eval.scopable(permission) {
		if locationID == "" {
			scopeCond = "(a.scope = 'global' OR a.scope = 'location')"
		} else {
			if !uuidcheck.Valid(locationID) {
				return HolderPage{}, invalid("locationId must be a UUID")
			}
			covering, err := s.ancestorsOrSelf(ctx, strings.ToLower(locationID))
			if err != nil {
				return HolderPage{}, err
			}
			if len(covering) == 0 {
				return HolderPage{}, invalid("locationId is not a Location")
			}
			args = append(args, covering)
			scopeCond = fmt.Sprintf("(a.scope = 'global' OR (a.scope = 'location' AND a.scope_location_id = ANY($%d::text[]::uuid[])))", len(args))
		}
	} else if locationID != "" && !uuidcheck.Valid(locationID) {
		return HolderPage{}, invalid("locationId must be a UUID")
	}
	cursor := ""
	if page.Cursor != "" {
		if !uuidcheck.Valid(page.Cursor) {
			return HolderPage{}, ErrInvalidCursor
		}
		args = append(args, page.Cursor)
		cursor = fmt.Sprintf(" AND a.id < $%d", len(args))
	}
	args = append(args, page.Limit+1)
	rows, err := s.pool.Query(ctx, `
		SELECT a.id::text, r.id::text, r.key, r.name, r.built_in, a.subject_type, a.subject_id::text, a.expires_at,
		       a.scope, COALESCE(a.scope_location_id::text, '')
		FROM platform.role_assignments a
		JOIN platform.roles r ON r.id = a.role_id AND r.deleted_at IS NULL
		WHERE a.revoked_at IS NULL AND (a.expires_at IS NULL OR a.expires_at > now()) AND `+scopeCond+`
		  AND (r.built_in OR EXISTS (SELECT 1 FROM platform.role_permissions rp WHERE rp.role_id = r.id AND rp.permission = $1))`+cursor+
		fmt.Sprintf(` ORDER BY a.id DESC LIMIT $%d`, len(args)), args...)
	if err != nil {
		return HolderPage{}, fmt.Errorf("list holders: %w", err)
	}
	defer rows.Close()
	var res HolderPage
	for rows.Next() {
		var h Holder
		if err := rows.Scan(&h.AssignmentID, &h.RoleID, &h.RoleKey, &h.RoleName, &h.BuiltInAdmin, &h.SubjectType, &h.SubjectID, &h.ExpiresAt,
			&h.Scope, &h.ScopeLocationID); err != nil {
			return HolderPage{}, fmt.Errorf("list holders: scan: %w", err)
		}
		res.Items = append(res.Items, h)
	}
	if err := rows.Err(); err != nil {
		return HolderPage{}, fmt.Errorf("list holders: %w", err)
	}
	if len(res.Items) > page.Limit {
		res.Items = res.Items[:page.Limit]
		res.NextCursor = res.Items[page.Limit-1].AssignmentID
	}
	if res.Items == nil {
		res.Items = []Holder{}
	}
	var users, groups []string
	for _, h := range res.Items {
		if h.SubjectType == SubjectUser {
			users = append(users, h.SubjectID)
		} else {
			groups = append(groups, h.SubjectID)
		}
	}
	if names, err := s.subjects.DisplayNames(ctx, users, groups); err == nil {
		for i := range res.Items {
			res.Items[i].SubjectDisplayName = names[res.Items[i].SubjectID]
		}
	}
	return res, nil
}

// MaxRoleMembers caps the effective members of a role returned in one read.
const MaxRoleMembers = 500

// Member is a User who holds a role.
type Member struct {
	UserID      string
	DisplayName string
	// Source is "direct" or "directory_group" (the first path found; direct paths are listed first).
	Source string
	// Global is true when any assignment path gives the role globally. Otherwise ScopeLocationIDs are the sorted
	// root Locations of the scoped assignments through which the User holds the role.
	Global           bool
	ScopeLocationIDs []string
}

// MemberList is the effective members of a role: Users assigned directly and the members of assigned Directory
// Groups (with observed nesting), capped at MaxRoleMembers; Capped says there are more.
type MemberList struct {
	Items  []Member
	Capped bool
}

// MembersOf returns the effective members of a role.
func (s *Service) MembersOf(ctx context.Context, roleID string) (MemberList, error) {
	if !uuidcheck.Valid(roleID) {
		return MemberList{}, ErrNotFound
	}
	if _, err := loadRole(ctx, s.pool, "r.id = $1", roleID); err != nil {
		return MemberList{}, err
	}
	rows, err := s.pool.Query(ctx, `
		SELECT subject_type, subject_id::text, COALESCE(scope_location_id::text, '') FROM platform.role_assignments
		WHERE role_id = $1 AND revoked_at IS NULL AND (expires_at IS NULL OR expires_at > now()) ORDER BY id`, roleID)
	if err != nil {
		return MemberList{}, fmt.Errorf("list role assignments: %w", err)
	}
	type path struct{ subject, location string }
	var direct, groups []path
	for rows.Next() {
		var typ string
		var p path
		if err := rows.Scan(&typ, &p.subject, &p.location); err != nil {
			rows.Close()
			return MemberList{}, fmt.Errorf("list role assignments: scan: %w", err)
		}
		if typ == SubjectUser {
			direct = append(direct, p)
		} else {
			groups = append(groups, p)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return MemberList{}, fmt.Errorf("list role assignments: %w", err)
	}
	// Group members are expanded per scope (global, then each scope Location), so each member carries the scope of
	// the group assignment that reaches them.
	byScope := map[string][]string{}
	var scopes []string
	for _, g := range groups {
		if _, ok := byScope[g.location]; !ok {
			scopes = append(scopes, g.location)
		}
		byScope[g.location] = append(byScope[g.location], g.subject)
	}
	sort.Strings(scopes)
	index := map[string]int{}
	var out MemberList
	add := func(id, source, location string) {
		if i, ok := index[id]; ok {
			m := &out.Items[i]
			if location == "" {
				m.Global, m.ScopeLocationIDs = true, nil
			} else if !m.Global && !slices.Contains(m.ScopeLocationIDs, location) {
				m.ScopeLocationIDs = append(m.ScopeLocationIDs, location)
				sort.Strings(m.ScopeLocationIDs)
			}
			return
		}
		if len(out.Items) >= MaxRoleMembers {
			out.Capped = true
			return
		}
		m := Member{UserID: id, Source: source, Global: location == ""}
		if location != "" {
			m.ScopeLocationIDs = []string{location}
		}
		index[id] = len(out.Items)
		out.Items = append(out.Items, m)
	}
	for _, p := range direct {
		add(p.subject, "direct", p.location)
	}
	for _, loc := range scopes {
		viaGroup, err := s.subjects.GroupMemberUserIDs(ctx, byScope[loc], MaxRoleMembers+1)
		if err != nil {
			return MemberList{}, fmt.Errorf("expand groups: %w", err)
		}
		for _, id := range viaGroup {
			add(id, SubjectDirectoryGroup, loc)
		}
	}
	if out.Items == nil {
		out.Items = []Member{}
	}
	ids := make([]string, len(out.Items))
	for i, m := range out.Items {
		ids[i] = m.UserID
	}
	if names, err := s.subjects.DisplayNames(ctx, ids, nil); err == nil {
		for i := range out.Items {
			out.Items[i].DisplayName = names[out.Items[i].UserID]
		}
	}
	sort.SliceStable(out.Items, func(i, j int) bool { return out.Items[i].DisplayName < out.Items[j].DisplayName })
	return out, nil
}

// TemplateView is a Role Template with its difference to the existing roles.
type TemplateView struct {
	Template
	// Roles lists the roles created from the template with the permission drift to the current template.
	Roles []TemplateRole
}

// TemplateRole is a role created from a template and how it differs from the template today.
type TemplateRole struct {
	RoleID          string
	RoleKey         string
	Name            string
	TemplateVersion int
	// Missing are template permissions the role does not hold; Extra are permissions the role holds beyond it.
	Missing []string
	Extra   []string
}

// ListTemplates returns the built-in templates with the roles created from them.
func (s *Service) ListTemplates(ctx context.Context) ([]TemplateView, error) {
	rs, err := s.ListRoles(ctx)
	if err != nil {
		return nil, err
	}
	out := []TemplateView{}
	for _, t := range Templates() {
		v := TemplateView{Template: t, Roles: []TemplateRole{}}
		for _, r := range rs {
			if r.TemplateKey != t.Key {
				continue
			}
			d := DiffPermissions(r.Permissions, t.Permissions)
			v.Roles = append(v.Roles, TemplateRole{RoleID: r.ID, RoleKey: r.Key, Name: r.Name, TemplateVersion: r.TemplateVersion,
				Missing: nonNil(d.Added), Extra: nonNil(d.Removed)})
		}
		out = append(out, v)
	}
	return out, nil
}

// Expiry job of role assignments (core, always on): the evaluator ignores an expired assignment immediately; this
// job writes the revocation and its audit event so history shows the end.
const (
	ExpireJobType    = "access.expire_assignments"
	ExpireJobTimeout = 2 * time.Minute
	ExpireInterval   = time.Minute
	expireBatch      = 200
)

// ExpireAssignments revokes the assignments whose expiry passed (one batch per call) as system actor
// access-expiry and audits each. It returns how many were revoked. It is idempotent.
func ExpireAssignments(ctx context.Context, pool *pgxpool.Pool, now time.Time) (int, error) {
	n := 0
	err := pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `
			SELECT a.id::text, a.role_id::text, a.subject_type, a.subject_id::text, a.expires_at, a.scope, COALESCE(a.scope_location_id::text, '')
			FROM platform.role_assignments a
			WHERE a.revoked_at IS NULL AND a.expires_at IS NOT NULL AND a.expires_at <= $1
			ORDER BY a.id LIMIT $2 FOR UPDATE OF a SKIP LOCKED`, now, expireBatch)
		if err != nil {
			return fmt.Errorf("find expired assignments: %w", err)
		}
		type due struct {
			id, roleID, typ, subject string
			expires                  time.Time
			scope, scopeLocationID   string
		}
		var list []due
		for rows.Next() {
			var d due
			if err := rows.Scan(&d.id, &d.roleID, &d.typ, &d.subject, &d.expires, &d.scope, &d.scopeLocationID); err != nil {
				rows.Close()
				return fmt.Errorf("find expired assignments: scan: %w", err)
			}
			list = append(list, d)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return fmt.Errorf("find expired assignments: %w", err)
		}
		actor := audit.SystemActor("access-expiry")
		corr := "access-expiry-" + now.UTC().Format("20060102T150405")
		for _, d := range list {
			if _, err := tx.Exec(ctx, `UPDATE platform.role_assignments SET revoked_at = now(), revoked_by = $2 WHERE id = $1 AND revoked_at IS NULL`,
				d.id, []byte(actorRef(actor))); err != nil {
				return fmt.Errorf("revoke expired assignment: %w", err)
			}
			meta := map[string]any{"roleId": d.roleID, "subjectType": d.typ, "subjectId": d.subject, "expiredAt": d.expires.UTC().Format(time.RFC3339),
				"scope": d.scope}
			if d.scopeLocationID != "" {
				meta["scopeLocationId"] = d.scopeLocationID
			}
			if err := audit.Record(ctx, tx, audit.Change{Action: "authorization.role.assignment_expired", TargetType: "role_assignment", TargetID: d.id,
				Actor: actor, CorrelationID: corr, Metadata: meta}); err != nil {
				return err
			}
			n++
		}
		return nil
	})
	return n, err
}

// NewExpireHandler is the handler of ExpireJobType. A backlog larger than one batch is worked off by the
// following runs.
func NewExpireHandler(pool *pgxpool.Pool) jobs.Handler {
	return func(ctx context.Context, _ jobs.Job) error {
		_, err := ExpireAssignments(ctx, pool, time.Now())
		return err
	}
}
