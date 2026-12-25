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

    await expect(page.getByRole('alert')).toHaveText('Could not check your status. Try again in a moment.');
    await expect(page.getByRole('heading', { name: 'Membership Pending' })).toBeVisible();
  });

  test('an invited member on the wrong Google account can choose another account', async ({ page }) => {
    await page.goto('/pending');
    await expect(page.getByText(`Signed in as ${member.email}`)).toBeVisible();
    await page.getByRole('button', { name: 'Sign in with a different account' }).click();

    // Signed out. Nothing starts a sign-in until the member asks for one,
    // in the old document or in the one the logout redirect loads.
    const signIn = page.getByRole('button', { name: 'Sign in with Google' });
    await expect(signIn).toBeVisible();
    await page.waitForURL(url => url.pathname === '/' && url.search === '');
    await expect(signIn).toBeVisible();
    expect(await page.evaluate(() => sessionStorage.getItem('e2e:login'))).toBeNull();
    expect(await page.evaluate(() => sessionStorage.getItem('e2e:authenticated'))).toBeNull();

    await signIn.click();
    await expect.poll(() => page.evaluate(() => sessionStorage.getItem('e2e:login')))
      .toBe(JSON.stringify({ appState: { returnTo: '/' }, authorizationParams: { connection: 'google-oauth2', prompt: 'select_account' } }));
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
    await expect(page.getByText(/this app cannot change that decision/i)).toBeVisible();
    // The status cannot change, so a check is not offered. Leaving still is.
    await expect(page.getByRole('button', { name: 'Check status' })).toHaveCount(0);
    await expect(page.getByRole('button', { name: 'Sign in with a different account' })).toBeVisible();
  });
});
