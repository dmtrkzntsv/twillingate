-- 053: spam state for form submissions (spec 2026-12-04-form-spam-filter).
-- spam_at set puts a submission in the spam view; spam_by is who made the
-- latest call (ai or user), spam_score the AI's probability, spam_check the
-- AI check's state (pending, done, failed; NULL for every existing row) and
-- spam_claimed_at when a worker started its call. held_notice is a bit set
-- whose one bit, 1, says a notification is owed and not yet delivered.
-- forms.draft_announced: existing forms count as announced.
-- submissions_pending (041) gains the attribution queue's spam terms, so
-- spam rows holding their event for weeks stay out of the index the
-- queue walks; its WHERE matches PendingSubmissions' terms.
ALTER TABLE submissions ADD COLUMN spam_at TEXT;
ALTER TABLE submissions ADD COLUMN spam_by TEXT;
ALTER TABLE submissions ADD COLUMN spam_score REAL;
ALTER TABLE submissions ADD COLUMN spam_check TEXT;
ALTER TABLE submissions ADD COLUMN spam_claimed_at TEXT;
ALTER TABLE submissions ADD COLUMN held_notice INTEGER NOT NULL DEFAULT 0;
ALTER TABLE forms ADD COLUMN draft_announced INTEGER NOT NULL DEFAULT 1;
CREATE INDEX idx_submissions_spam ON submissions(project_id, form, spam_at) WHERE spam_at IS NOT NULL;
CREATE INDEX idx_submissions_spam_pending ON submissions(received_at) WHERE spam_check = 'pending';
DROP INDEX submissions_pending;
CREATE INDEX submissions_pending ON submissions (received_at)
  WHERE pending_event IS NOT NULL AND spam_at IS NULL AND spam_check IS NOT 'pending';
