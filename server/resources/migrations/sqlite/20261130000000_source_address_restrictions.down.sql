-- Rollback: drops the retrieval lock, its notification claim and the
-- retrieval outcome. Every enrollment's lock is lost, so its code can be
-- redeemed from anywhere again; refused retrieval rows stay, still
-- recorded with succeeded false and serial 0, but no longer say why.
ALTER TABLE enrollment_retrievals DROP COLUMN outcome;
ALTER TABLE enrollments DROP COLUMN last_source_refused_notified_at;
ALTER TABLE enrollments DROP COLUMN retrieval_networks;
