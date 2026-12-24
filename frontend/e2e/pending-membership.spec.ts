import { test, expect, json, member } from './support/fixtures';

test.describe('a member waiting for approval', () => {
  test.use({ identity: 'pending' });

  test('Check status moves a newly approved member into the app without a reload', async ({ page }) => {
    await page.goto('/pending');
    await expect(page.getByRole('heading', { name: 'Membership Pending' })).toBeVisible();
    await expect(page.getByText(/be notified/i)).toHaveCount(0);

    await page.evaluate(() => { (window as unknown as { __kept?: boolean }).__kept = true; });
    // An admin approves the request while this screen stays open.
    await page.route('**/api/users/me', route => json(route, { ...member, membership_status: 'approved' }));
    await page.getByRole('button', { name: 'Check status' }).click();

    await expect(page).toHaveURL(/\/dashboard$/);
    await expect(page.getByRole('heading', { name: 'Membership Pending' })).toHaveCount(0);
    // Still the first document: the move was a client-side route change.
    expect(await page.evaluate(() => (window as unknown as { __kept?: boolean }).__kept)).toBe(true);
  });

  test('Check status reports a request that is still pending and keeps focus on the button', async ({ page }) => {
    await page.goto('/pending');
    const check = page.getByRole('button', { name: 'Check status' });
    await check.click();

    await expect(page.getByRole('status')).toHaveText(/still waiting for approval/i);
    await expect(check).toBeFocused();
    await expect(page).toHaveURL(/\/pending$/);
  });

  test('Check status shows a rejection made while the screen stayed open', async ({ page }) => {
    await page.goto('/pending');
    await page.route('**/api/users/me', route => json(route, { ...member, membership_status: 'rejected' }));
    await page.getByRole('button', { name: 'Check status' }).click();

    await expect(page.getByRole('heading', { name: 'Request Not Approved' })).toBeVisible();
    await expect(page.getByRole('status')).toHaveText(/was not approved/i);
  });

  test('Check status shows an error when the server cannot be read', async ({ page }) => {
    await page.goto('/pending');
    await page.route('**/api/users/me', route => json(route, { error: 'unavailable' }, 503));
    await page.getByRole('button', { name: 'Check status' }).click();

    await expect(page.getByRole('alert')).toHaveText(/could not check your status/i);
    await expect(page.getByRole('heading', { name: 'Membership Pending' })).toBeVisible();
  });

  test('an invited member on the wrong Google account can choose another account', async ({ page }) => {
    await page.goto('/pending');
    await expect(page.getByText(`Signed in as ${member.email}`)).toBeVisible();
    await page.getByRole('button', { name: 'Sign in with a different account' }).click();

    // Signed out, then sent on to Google with the account chooser requested.
    await expect.poll(() => page.evaluate(() => sessionStorage.getItem('e2e:login')))
      .toBe(JSON.stringify({ appState: { returnTo: '/' }, authorizationParams: { connection: 'google-oauth2', prompt: 'select_account' } }));
    expect(await page.evaluate(() => sessionStorage.getItem('e2e:authenticated'))).toBeNull();
    expect(await page.evaluate(() => sessionStorage.getItem('rally:switch-account'))).toBeNull();
  });
});

test.describe('a member whose request was rejected', () => {
  test.use({ identity: 'rejected' });

  test('sees that the request was not approved, not that it is pending', async ({ page }) => {
    await page.goto('/dashboard');
    await expect(page).toHaveURL(/\/pending$/);
    await expect(page.getByRole('heading', { name: 'Request Not Approved' })).toBeVisible();
    await expect(page.getByText('Membership Pending')).toHaveCount(0);
    await expect(page.getByText(/contact a club admin/i)).toBeVisible();
  });
});
