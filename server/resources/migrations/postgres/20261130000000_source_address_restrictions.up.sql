-- Approver-chosen source-address restrictions on service enrollments
-- (cert_options.service.source_address, docs/proposals/
-- source-address-restrictions.md).
--
-- enrollments.retrieval_networks: the networks `service retrieve` may
-- redeem this enrollment's code from, a JSON-encoded sorted array of CIDRs,
-- frozen at approval. NULL or an empty array means no lock, which is what
-- every enrollment approved before this migration gets, so all of them keep
-- working. Kept out of option_set on purpose: everything in option_set
-- becomes part of the certificate.
--
-- enrollments.last_source_refused_notified_at: when the owners were last
-- mailed about a retrieval refused for its address, claimed atomically the
-- same way last_expired_attempt_notified_at is, so the cooldown holds
-- across instances. NULL means never.
--
-- enrollment_retrievals.outcome: why the row exists. NULL for rows written
-- before this migration, then 'succeeded', 'sign_failed' or
-- 'refused_source'. Not a CHECK-constrained enum: the Go side
-- (model.RetrievalOutcome) is the authority, and a downgrade must leave rows
-- inert rather than block a migration. A refused_source row has
-- certificate_serial 0, since no certificate is ever issued for it.
ALTER TABLE enrollments ADD COLUMN retrieval_networks TEXT;
ALTER TABLE enrollments ADD COLUMN last_source_refused_notified_at TIMESTAMPTZ;
ALTER TABLE enrollment_retrievals ADD COLUMN outcome TEXT;
