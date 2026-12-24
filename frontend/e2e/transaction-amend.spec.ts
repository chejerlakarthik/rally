import { test, expect, json } from './support/fixtures';

const roll = [
  { user_id: 'member-1', name: 'Alex', balance_cents: 5000 },
  { user_id: 'member-2', name: 'Blair', balance_cents: 3200 },
  { user_id: 'member-3', name: 'Casey', balance_cents: 1500 },
];
const share = (id: string, user: string, name: string, charge: number, balance: number) => ({
  id, user_id: user, member_name: name, inactive: false, charge_cents: charge, paid_cents: 0,
  amount_cents: -charge, balance_after_cents: balance,
});
const game = {
  session_id: 'session-1', title: 'Friday badminton', played_date: '2026-10-02', date_basis: 'title',
  total_charged_cents: 15000, reversed: false, source_count: 1, transaction_id: 'transaction-s1',
  settlement_id: 'settlement-1', amended: false, history: [],
  shares: [share('g1', 'member-1', 'Alex', 5834, 4166), share('g2', 'member-2', 'Blair', 3333, -133), share('g3', 'member-3', 'Casey', 5833, -4333)],
};
const seed = {
  kind: 'session_settlement', transaction_id: 'transaction-s1', actionable: true,
  settlement: {
    session_id: 'session-1', session_title: 'Friday badminton', settlement_id: 'settlement-1',
    input: {
      per_hour: true, base_hours: 2, base_rate_cents: 3000, extra_hours: 1, extra_rate_cents: 3000,
      shuttles_per_hour: 5, actual_shuttles: 15,
      lines: [
        { user_id: 'member-1', hours_played: [1, 2, 3], in_base: true, in_extra: true, comped: false },
        { user_id: 'member-2', hours_played: [1, 2], in_base: true, in_extra: false, comped: false },
        { user_id: 'member-3', hours_played: [1, 2, 3], in_base: true, in_extra: true, comped: false },
      ],
    },
  },
};
const band = (hours: number, court: number, units: number, value: number, heads: number) => ({
  hours, court_cents: court, shuttle_units: units, shuttle_cents: value, total_cents: court + value, heads,
});
function amendPreview(extraRate: number) {
  const changed = extraRate !== 3000;
  const lines = [
    { user_id: 'member-1', name: 'Alex', in_base: true, in_extra: true, comped: false, hours_played: [1, 2, 3], amount_cents: changed ? 5784 : 5834 },
    { user_id: 'member-2', name: 'Blair', in_base: true, in_extra: false, comped: false, hours_played: [1, 2], amount_cents: 3333 },
    { user_id: 'member-3', name: 'Casey', in_base: true, in_extra: true, comped: false, hours_played: [1, 2, 3], amount_cents: changed ? 5783 : 5833 },
  ];
  return {
    kind: 'session_settlement', transaction_id: 'transaction-s1', fingerprint: `fingerprint-${extraRate}`, title: 'Friday badminton',
    old_total_cents: 15000, new_total_cents: changed ? 14900 : 15000,
    changes: lines.map((line, index) => ({ user_id: line.user_id, member_name: line.name, old_cents: game.shares[index].charge_cents, new_cents: line.amount_cents })),
    assets: {
      before: { bank_cents: 40000, court_credit_cents: 500, shuttle_units: 0, shuttle_value_cents: 0 },
      after: { bank_cents: 40000, court_credit_cents: changed ? -400 : -500, shuttle_units: 0, shuttle_value_cents: 0 },
    },
    settlement_preview: {
      bands: { base: band(2, 6000, 10, 4000, 3), extra: band(1, extraRate, 5, 2000, 2) },
      totals: { court_cents: 6000 + extraRate, shuttle_cents: 6000, shuttle_units: 15, charged_cents: changed ? 14900 : 15000, surplus_cents: 0 },
      lines, stock_after: { units: 0, amount_cents: 0 },
    },
  };
}
const reason = 'Venue charged $29/h for the extra court.';
const amendedView = {
  settlement_id: 'settlement-2', transaction_id: 'transaction-s3', amended: true, reason,
  history: [{ action: 'amended', recorded_at: '2026-10-07T01:00:00Z', actor_name: 'Alex', reason, old_total_cents: 15000, new_total_cents: 14900,
    changes: [{ user_id: 'member-1', member_name: 'Alex', old_cents: 5834, new_cents: 5784 }, { user_id: 'member-3', member_name: 'Casey', old_cents: 5833, new_cents: 5783 }] }],
  session: { id: 'session-1', title: 'Friday badminton', starts_at: '2026-10-02T07:00:00Z', ends_at: '2026-10-02T10:00:00Z' },
  rates: { base_hours: 2, base_rate_cents: 3000, extra_hours: 1, extra_rate_cents: 2900, shuttles_per_hour: 5, actual_shuttles: 15 },
  ...amendPreview(2900).settlement_preview,
  settled_at: '2026-10-07T01:00:00Z', reversed_at: null,
};
const dinner = {
  transaction_id: 'transaction-e2', description: 'Dinner after Friday badminton', occurred_on: '2026-10-07', category: 'food',
  total_cents: 8400, payer: { user_id: 'member-1', name: 'Alex', bank: false }, split_method: 'equal',
  reversed: false, amended: false, shares_available: true, history: [],
  shares: [
    { id: 'x1', user_id: 'member-1', member_name: 'Alex', inactive: false, share_cents: 2800, paid_cents: 8400, amount_cents: 5600, balance_after_cents: 5000 },
    { id: 'x2', user_id: 'member-2', member_name: 'Blair', inactive: false, share_cents: 2800, paid_cents: 0, amount_cents: -2800, balance_after_cents: 3200 },
    { id: 'x3', user_id: 'member-3', member_name: 'Casey', inactive: false, share_cents: 2800, paid_cents: 0, amount_cents: -2800, balance_after_cents: 1500 },
  ],
};

async function snap(page: import('@playwright/test').Page, project: string, name: string) {
  const dir = process.env.SCREENSHOT_DIR;
  if (dir) await page.screenshot({ path: `${dir}/${project}-${name}.png`, fullPage: project === 'chromium' });
}

test.describe('Admin amend and reverse', () => {
  test.use({ identity: 'admin' });

  test('amends a settlement’s extra-hour rate with a reason', async ({ page }, testInfo) => {
    const project = testInfo.project.name;
    const previews: Array<{ settlement: { extra_rate_cents?: number } }> = [];
    const confirms: unknown[] = [];
    await page.route('**/api/accounts', route => json(route, { items: roll }));
    await page.route('**/api/admin/users', route => json(route, []));
    await page.route('**/api/accounts/activity?*', route => json(route, { total: 1, items: [{ id: 'a1', occurred_at: '2026-10-02T11:00:00Z', game }] }));
    await page.route('**/api/admin/transactions/transaction-s1/amend', route => {
      if (route.request().method() === 'GET') return json(route, seed);
      confirms.push(route.request().postDataJSON());
      return json(route, { replacement: { id: 'transaction-s3' }, reversal: { id: 'transaction-s2' } }, 201);
    });
    await page.route('**/api/admin/transactions/transaction-s1/amend/preview', route => {
      const body = route.request().postDataJSON();
      previews.push(body);
      return json(route, amendPreview(body.settlement.extra_rate_cents));
    });
    await page.route('**/api/sessions/session-1/settlement*', route => json(route, amendedView));

    await page.goto('/money?tab=ledger');
    await page.getByRole('button', { name: 'Show shares for Friday badminton' }).click();
    await page.getByRole('link', { name: 'Amend Friday badminton' }).click();
    await expect(page.getByRole('heading', { name: 'Amend settlement' })).toBeVisible();

    const rate = page.getByLabel('Extra-hour court rate ($/hour)');
    await expect(rate).toHaveValue('30.00');
    await expect(page.getByRole('region', { name: 'Amend changes' }).getByRole('status')).toContainText('No member’s charge changes yet.');
    await rate.fill('29.00');
    const changes = page.getByRole('region', { name: 'Amend changes' });
    await expect(changes.getByRole('row', { name: /Alex/ })).toContainText('-$0.50');
    await expect(changes).toContainText('$150.00 → $149.00');
    await expect(changes.getByText('Below zero')).toBeVisible();
    await snap(page, project, 'amend-1-settlement-preview');

    await page.getByLabel('Reason for the amend (required)').fill(reason);
    await page.getByRole('button', { name: 'Amend settlement' }).click();
    await expect(page).toHaveURL(/\/sessions\/session-1\/settlement$/);
    await expect(page.getByText(`Reason: ${reason}`).first()).toBeVisible();
    await expect(page.getByRole('region', { name: 'History' })).toContainText('Alex $58.34 → $57.84');
    await snap(page, project, 'amend-2-settlement-amended');

    const last = previews[previews.length - 1];
    expect(last.settlement.extra_rate_cents).toBe(2900);
    expect(confirms).toEqual([{
      settlement: last.settlement, reason,
      request_id: expect.stringMatching(/^[0-9a-f-]{36}$/), expected_fingerprint: 'fingerprint-2900',
    }]);
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true);
  });

  test('reverses a shared expense from the ledger with a reason', async ({ page }, testInfo) => {
    const project = testInfo.project.name;
    const writes: unknown[] = [];
    let reversed = false;
    await page.route('**/api/accounts/activity?*', route => json(route, { total: 1, items: [{
      id: 'e2', occurred_at: '2026-10-07T01:00:00Z',
      expense: reversed ? { ...dinner, reversed: true, reason: 'Recorded twice',
        history: [{ action: 'reversed', recorded_at: '2026-10-07T01:00:00Z', actor_name: 'Alex', reason: 'Recorded twice', old_total_cents: 8400, changes: [] }] } : dinner,
    }] }));
    await page.route('**/api/admin/transactions/transaction-e2/reverse', route => {
      writes.push(route.request().postDataJSON());
      reversed = true;
      return json(route, { id: 'transaction-e9', kind: 'reversal' }, 201);
    });

    await page.goto('/money?tab=ledger');
    await expect(page.getByText('Paid by Alex')).toBeVisible();
    await page.getByRole('button', { name: 'Show shares for Dinner after Friday badminton' }).click();
    await expect(page.getByText('Paid $84.00 for the group. Balance change: +$56.00.')).toBeVisible();
    await page.getByRole('button', { name: 'Reverse Dinner after Friday badminton' }).click();
    const question = page.getByRole('group', { name: 'Reverse Dinner after Friday badminton?' });
    await question.getByRole('button', { name: 'Reverse expense' }).click();
    await expect(question.getByRole('alert')).toContainText('Enter a reason');
    expect(writes).toEqual([]);

    await question.getByLabel('Reason (required)').fill('Recorded twice');
    await snap(page, project, 'reverse-1-expense-reason');
    await question.getByRole('button', { name: 'Reverse expense' }).click();
    await expect(page.getByText('Reversed', { exact: true })).toBeVisible();
    await expect(page.getByText('Reason: Recorded twice')).toBeVisible();
    await expect(page.getByRole('button', { name: /^Reverse / })).toHaveCount(0);
    expect(writes).toEqual([{ reason: 'Recorded twice', request_id: expect.stringMatching(/^[0-9a-f-]{36}$/) }]);
    await snap(page, project, 'reverse-2-expense-reversed');
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true);
  });
});

test.describe('Reviewed top-up', () => {
  test.use({ identity: 'admin' });

  test('keeps edits and requires renewed review after a stale confirmation', async ({ page }) => {
    const original = { user_id: 'member-1', amount_cents: 5000, occurred_on: '2026-10-02', description: 'Original deposit' };
    const transfer = {
      id: 'entry-topup', transaction_id: 'topup-1', occurred_at: '2026-10-02T00:00:00Z',
      kind: 'player_topup', description: original.description, category: 'topup', user_id: 'member-1',
      member_name: 'Alex', amount_cents: 5000, balance_after_cents: 5000, inactive: false, reversed: false,
    };
    await page.route('**/api/accounts/activity?*', (route) => json(route, {
      items: [{ id: 'topup-1', occurred_at: transfer.occurred_at, entry: transfer }], total: 1,
    }));
    await page.route('**/api/admin/users', (route) => json(route, [
      { id: 'member-1', name: 'Alex', membership_status: 'approved' },
      { id: 'member-2', name: 'Blair', membership_status: 'approved' },
    ]));
    let reviews = 0;
    let submissions = 0;
    await page.route('**/api/admin/transactions/topup-1/amend/preview', async (route) => {
      reviews++;
      expect(route.request().postDataJSON()).toEqual({ topup: {
        user_id: 'member-2', amount_cents: 4000, occurred_on: '2026-10-01', description: 'Corrected deposit',
      } });
      const assets = { bank_cents: 5000, court_credit_cents: 0, shuttle_units: 0, shuttle_value_cents: 0 };
      await json(route, {
        kind: 'player_topup', transaction_id: 'topup-1', title: 'Original deposit', fingerprint: `topup-review-${reviews}`,
        old_total_cents: 5000, new_total_cents: 4000, changes: [],
        assets: { before: assets, after: { ...assets, bank_cents: 4000 } },
        topup_balances: [{ user_id: 'member-2', member_name: 'Blair', before_cents: 0, after_cents: 4000 }],
      });
    });
    await page.route('**/api/admin/transactions/topup-1/amend', async (route) => {
      if (route.request().method() === 'GET') {
        await json(route, { kind: 'player_topup', transaction_id: 'topup-1', actionable: true, topup: { input: original, member_name: 'Alex' } });
        return;
      }
      submissions++;
      expect(route.request().postDataJSON()).toMatchObject({ reason: 'Wrong member', expected_fingerprint: `topup-review-${submissions}` });
      if (submissions === 1) {
        await route.fulfill({ status: 409, json: { code: 'stale_preview', message: 'Refresh the review' } });
        return;
      }
      await route.fulfill({ status: 201, json: {} });
    });

    await page.goto('/money?tab=ledger');
    await page.getByRole('link', { name: 'Amend Original deposit' }).click();
    await page.getByLabel('Member', { exact: true }).selectOption('member-2');
    await page.getByLabel('Amount', { exact: true }).fill('40.00');
    await page.getByLabel('Date (Sydney)').fill('2026-10-01');
    await page.getByLabel('Note').fill('Corrected deposit');
    await page.getByRole('button', { name: 'Review changes' }).click();
    await page.getByLabel('Reason (required)').fill('Wrong member');
    await page.getByRole('button', { name: 'Confirm amendment' }).click();
    await expect(page.getByRole('alert')).toHaveText(/balances changed/);
    await expect(page.getByLabel('Note')).toHaveValue('Corrected deposit');
    await page.getByRole('button', { name: 'Review changes' }).click();
    await expect(page.getByLabel('Reason (required)')).toHaveValue('Wrong member');
    await page.getByRole('button', { name: 'Confirm amendment' }).click();
    await expect(page).toHaveURL(/\/money\?tab=ledger$/);
    expect(submissions).toBe(2);
  });
});
