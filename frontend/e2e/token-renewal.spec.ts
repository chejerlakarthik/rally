import { test, expect, detail, json } from './support/fixtures';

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
