# Tasks

- [x] Add service operation and guarded admin endpoint; document API.
- [x] Add shared review and cancellation UI to manual and advanced forms, with a contextual assistant link.
- [x] Cover validation, permissions, history retention, side effects and races against actual database operations.
- [x] Cover UI confirmation, retry, duplicate prevention and completed cancellation states.
- [x] Run frontend checks and backend race tests on a disposable database.

Mobile preview verified at 390px: opening the action hides expense inputs, confirmation identifies the session, and success shows No settlement required with Home/session links. Temporary preview files and browser tab were removed. All 569 frontend tests pass with coverage above the configured floors; build and lint pass (one pre-existing SessionDetail hook warning). Full backend race suite passes on disposable PostgreSQL 16; backend coverage is 74.4%, above the 60% floor. The disposable database was removed after verification. This feature has not been deployed.
