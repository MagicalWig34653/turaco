/**
 * Confirming with Microsoft leaves the app. A throttled confirmation comes back on the sign-in page, which a
 * signed-in person never sees, so the page they were on is remembered here.
 */
const RETURN_KEY = 'turaco.stepUpReturnTo';

export function startStepUp() {
  const returnTo = `${window.location.pathname}${window.location.search}${window.location.hash}`;
  window.sessionStorage.setItem(RETURN_KEY, returnTo);
  window.location.assign(
    `/api/v1/auth/entra/start?stepUp=1&returnTo=${encodeURIComponent(returnTo)}`,
  );
}

/** Where a signed-in person goes from the sign-in page, and whether a lock sent them there. */
export function leaveSignInPage(search: string) {
  const throttled = new URLSearchParams(search).get('error') === 'entra_throttled';
  const returnTo = window.sessionStorage.getItem(RETURN_KEY);
  return { throttled, target: throttled && returnTo ? returnTo : '/' };
}
