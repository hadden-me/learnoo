-- Issue #60: structured, versioned review checklist recorded with each
-- lesson review decision.
--
-- Conventions of 0004_lessons.sql and later apply: guards raise SQLSTATE
-- LRN01 and are named zz_guard_* so they fire after any trigger that changes
-- NEW; every function pins search_path to pg_catalog, pg_temp and reaches
-- other tables through TG_TABLE_SCHEMA (EXECUTE format('%I...') with bound
-- parameters), so a temporary table of the calling role cannot shadow them.
-- No function is SECURITY DEFINER; the guards bind the application's
-- least-privilege role, not a superuser or table owner.
--
-- Historical rows: review_decisions rows created before this migration keep
-- checklist_version and checklist_answers NULL rather than fabricating past
-- answers. Every new review_decisions row inserted after this migration must
-- record the active checklist version and valid answers:
--
--   * approve: every item of the active checklist version must be 'confirmed'.
--   * request_changes: each listed item must belong to the active checklist
--     version with value 'confirmed' or 'failed' (empty object allowed when no
--     specific checklist item is marked).
--
-- Both review_checklist_versions and review_decisions are immutable:
-- review_decisions already rejects UPDATE, DELETE and TRUNCATE (0006), and
-- review_checklist_versions rejects runtime INSERT, UPDATE, DELETE and
-- TRUNCATE so new versions are introduced only by migrations and historical
-- wording/items are never rewritten.

CREATE TABLE review_checklist_versions (
    version    integer     PRIMARY KEY,
    items      text[]      NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT review_checklist_versions_positive CHECK (version >= 1),
    CONSTRAINT review_checklist_versions_nonempty CHECK (cardinality(items) >= 1)
);

-- Seed proposed v1 checklist items before attaching the insert guard.
INSERT INTO review_checklist_versions (version, items) VALUES (
    1,
    ARRAY[
        'mathematical_accuracy',
        'curriculum_alignment',
        'language_clarity',
        'exercises_and_solutions',
        'media_rights'
    ]
);

CREATE FUNCTION review_checklist_versions_guard_insert() RETURNS trigger
LANGUAGE plpgsql SET search_path = pg_catalog, pg_temp AS $$
BEGIN
    RAISE EXCEPTION 'review_checklist_versions are defined by migrations only' USING ERRCODE = 'LRN01';
END;
$$;

CREATE TRIGGER zz_guard_review_checklist_versions_insert
    BEFORE INSERT ON review_checklist_versions
    FOR EACH ROW EXECUTE FUNCTION review_checklist_versions_guard_insert();

CREATE TRIGGER zz_guard_review_checklist_versions_append_only
    BEFORE UPDATE OR DELETE ON review_checklist_versions
    FOR EACH ROW EXECUTE FUNCTION review_audit_append_only();

CREATE TRIGGER zz_guard_review_checklist_versions_no_truncate
    BEFORE TRUNCATE ON review_checklist_versions
    FOR EACH STATEMENT EXECUTE FUNCTION review_audit_append_only();

ALTER TABLE review_decisions
    ADD COLUMN checklist_version integer REFERENCES review_checklist_versions (version),
    ADD COLUMN checklist_answers jsonb,
    ADD CONSTRAINT review_decisions_checklist_pair CHECK ((checklist_version IS NULL) = (checklist_answers IS NULL)),
    ADD CONSTRAINT review_decisions_checklist_object CHECK (checklist_answers IS NULL OR jsonb_typeof(checklist_answers) = 'object');

-- Sorts after zz_guard_review_decisions_insert so authorization, self-review
-- and in-review status checks run first.
CREATE FUNCTION review_decisions_guard_checklist() RETURNS trigger
LANGUAGE plpgsql SET search_path = pg_catalog, pg_temp AS $$
DECLARE
    active_version integer;
    allowed_items  text[];
    k              text;
    v              jsonb;
    item           text;
BEGIN
    IF NEW.checklist_version IS NULL OR NEW.checklist_answers IS NULL THEN
        RAISE EXCEPTION 'review decision requires checklist version and answers' USING ERRCODE = 'LRN01';
    END IF;
    EXECUTE format('SELECT version, items FROM %I.review_checklist_versions ORDER BY version DESC LIMIT 1', TG_TABLE_SCHEMA)
       INTO active_version, allowed_items;
    IF active_version IS NULL OR NEW.checklist_version IS DISTINCT FROM active_version THEN
        RAISE EXCEPTION 'checklist_version % is not the active checklist version (%)', NEW.checklist_version, active_version
            USING ERRCODE = 'LRN01';
    END IF;
    IF pg_catalog.jsonb_typeof(NEW.checklist_answers) IS DISTINCT FROM 'object' THEN
        RAISE EXCEPTION 'checklist_answers must be a JSON object' USING ERRCODE = 'LRN01';
    END IF;
    FOR k, v IN SELECT key, value FROM pg_catalog.jsonb_each(NEW.checklist_answers)
    LOOP
        IF NOT (k = ANY (allowed_items)) THEN
            RAISE EXCEPTION 'unknown checklist item % for version %', k, NEW.checklist_version USING ERRCODE = 'LRN01';
        END IF;
        IF pg_catalog.jsonb_typeof(v) IS DISTINCT FROM 'string' OR (v #>> '{}') NOT IN ('confirmed', 'failed') THEN
            RAISE EXCEPTION 'invalid checklist answer for item %', k USING ERRCODE = 'LRN01';
        END IF;
    END LOOP;
    IF NEW.action = 'approve' THEN
        FOREACH item IN ARRAY allowed_items
        LOOP
            IF NOT (NEW.checklist_answers ? item) OR (NEW.checklist_answers ->> item) IS DISTINCT FROM 'confirmed' THEN
                RAISE EXCEPTION 'approval requires checklist item % to be confirmed', item USING ERRCODE = 'LRN01';
            END IF;
        END LOOP;
    END IF;
    RETURN NEW;
END;
$$;

CREATE TRIGGER zz_guard_review_decisions_insert_checklist
    BEFORE INSERT ON review_decisions
    FOR EACH ROW EXECUTE FUNCTION review_decisions_guard_checklist();
