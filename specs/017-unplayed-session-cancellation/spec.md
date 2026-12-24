# Mark an unplayed session cancelled from expenses

Approved admins can explicitly mark a finished native session as cancelled from the expense form, including the advanced form for guests. A separate confirmation identifies the session, accepts an optional reason (at most 1000 characters), and states that it creates no charges, consumes no stock and sends no retrospective notifications. Cancellation does not require attendance, hours or shuttle inputs.

Retain RSVPs and the session; show Cancelled / No settlement required in history and exclude it from outstanding expenses. An already cancelled session is an idempotent success. Refuse future or ongoing sessions, imported sessions, any native settlement history (including reversals), and any recorded game results (including voided results). Existing upcoming cancellation continues to announce cancellations normally.

Failures preserve the reason and allow retry. While confirming cancellation, expense controls are hidden; after success show cancellation confirmation and navigation back to Home or the session. Backend locking must serialize cancellation with settlement and game creation.
