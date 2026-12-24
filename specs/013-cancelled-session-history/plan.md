# Plan

Expose the native session's stored status in the existing history query and response, with no native status for imported date-only history. Add the optional frontend/API field and branch the history card on explicit cancellation before settlement state. Keep imported grouping and pagination intact. Verify native SQL state propagation, imported history, and rendered card states.

For dashboard expense prompts, retain the existing SQL exclusion of cancelled sessions, select their stored status into the response, and defensively filter explicit cancellations before storing dashboard expense rows. Test mixed and cancellation-only responses, including both member and admin views. Verify the affected production record separately if authenticated access is available.
