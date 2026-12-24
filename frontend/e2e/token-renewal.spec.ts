import { test, expect, detail, json, member } from './support/fixtures';

const sessionLink = { name: 'Friday badminton, Friday, 16 October 2026' };

test('a read rejected with 401 renews the token once and then loads', async ({ page }) => {
  let rejected = false;
  await page.route('**/api/sessions/session-1', route => {
    if (rejected) return json(route, detail());
    rejected = true;
    return json(route, { error: 'Token is expired' }, 401);
  });
  await page.goto('/dashboard');
  await page.getByRole('link', sessionLink).click();
  await expect(page.getByRole('heading', { name: 'Friday badminton' })).toBeVisible();
  expect(await page.evaluate(() => sessionStorage.getItem('e2e:forced-renewals'))).toBe('1');
});

test('an open tab whose session can no longer renew shows one sign-in message', async ({ page }) => {
  let detailRequests = 0;
  await page.route('**/api/sessions/session-1', route => { detailRequests += 1; return json(route, detail()); });
  await page.goto('/dashboard');
  await expect(page.getByRole('link', sessionLink)).toBeVisible();
  await page.evaluate(() => sessionStorage.setItem('e2e:token-error', 'login_required'));
  await page.getByRole('link', sessionLink).click();
  const notice = page.getByRole('alert').filter({ hasText: 'Your sign-in has expired. Sign in again to continue.' });
  await expect(notice).toHaveCount(1);
  expect(detailRequests).toBe(0);
  await notice.getByRole('button', { name: 'Sign in again' }).click();
  await expect.poll(() => page.evaluate(() => sessionStorage.getItem('e2e:login'))).not.toBeNull();
});

test('a save rejected with 401 renews the token and keeps the page and its typed text', async ({ page }) => {
  let callbacks = 0;
  await page.route('**/api/auth/callback', route => { callbacks += 1; return json(route, { user: member }); });
  const saves: Array<string | undefined> = [];
  await page.route('**/api/users/me', route => {
    if (route.request().method() !== 'PUT') return json(route, member);
    saves.push(route.request().postDataJSON().nickname);
    // The first save meets an expired token. The retry fails for another reason,
    // so the form must still show what the member typed, with the error.
    return saves.length === 1
      ? json(route, { error: 'Token is expired' }, 401)
      : json(route, { error: 'Profile save unavailable. Try again.' }, 503);
  });
  await page.goto('/profile');
  const nickname = page.getByLabel('Nickname', { exact: true });
  await nickname.fill('Ace');
  // StrictMode in the dev server can sync twice at load, so compare with the count before the save.
  const callbacksAtLoad = callbacks;
  await page.getByRole('button', { name: 'Save Changes' }).click();
  await expect(page.getByText('Profile save unavailable. Try again.')).toBeVisible();
  await expect(nickname).toHaveValue('Ace');
  expect(saves).toEqual(['Ace', 'Ace']);
  expect(await page.evaluate(() => sessionStorage.getItem('e2e:forced-renewals'))).toBe('1');
  expect(callbacks).toBe(callbacksAtLoad);
});
