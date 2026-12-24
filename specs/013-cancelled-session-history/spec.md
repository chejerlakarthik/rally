# Cancelled session history (#118)

Show stored native cancellation in session history as **Cancelled** with **No settlement required**. Do not offer settlement or game entry for cancelled sessions. Missing settlement alone never means cancellation. Played unsettled sessions retain their actions; settled and imported sessions retain costs and splits. No data repair or migration is required.

The dashboard must also exclude explicitly cancelled sessions from both the expense prompt and its count, for admins and members. If all returned rows are cancelled, hide the prompt. The outstanding-expenses response must retain the stored native status. Do not infer cancellation from an announcement or lack of settlement.
