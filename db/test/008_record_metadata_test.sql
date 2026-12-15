\set ON_ERROR_STOP on
\connect paperstacks

BEGIN;
SET LOCAL ROLE app_rw;

INSERT INTO public.app_user (external_id, email) VALUES
    ('metadata-owner', 'metadata-owner@example.invalid');

INSERT INTO public.paper (uuid, owner_external_id, title)
VALUES ('62000000-0000-0000-0000-000000000001', 'metadata-owner', 'Metadata test');
INSERT INTO public.stack (uuid, name, owner_external_id)
VALUES ('62000000-0000-0000-0000-000000000002', 'Metadata test', 'metadata-owner');

-- Save initial timestamps to verify creation metadata survives updates.
CREATE TEMP TABLE metadata_initial ON COMMIT DROP AS
SELECT 'paper' AS entity, uuid, created_at, updated_at FROM public.paper
WHERE uuid = '62000000-0000-0000-0000-000000000001'
UNION ALL
SELECT 'stack', uuid, created_at, updated_at FROM public.stack
WHERE uuid = '62000000-0000-0000-0000-000000000002';

DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM metadata_initial WHERE created_at IS NULL OR updated_at IS DISTINCT FROM created_at) THEN
        RAISE EXCEPTION 'Creation and initial update timestamps must be populated equally';
    END IF;
END
$$;

-- Distinct statements in the same transaction must have distinct update times.
SELECT pg_sleep(0.01);
UPDATE public.paper SET title = 'Edited', updated_at = '2000-01-01Z'
WHERE uuid = '62000000-0000-0000-0000-000000000001';
UPDATE public.stack SET name = 'Edited', updated_at = '2000-01-01Z'
WHERE uuid = '62000000-0000-0000-0000-000000000002';

DO $$
BEGIN
    IF EXISTS (
        SELECT 1 FROM metadata_initial i
        LEFT JOIN (
            SELECT 'paper' AS entity, uuid, created_at, updated_at FROM public.paper
            UNION ALL
            SELECT 'stack', uuid, created_at, updated_at FROM public.stack
        ) current_row USING (entity, uuid)
        WHERE current_row.created_at IS DISTINCT FROM i.created_at
           OR current_row.updated_at <= i.updated_at
    ) THEN
        RAISE EXCEPTION 'Updates must preserve created_at and advance updated_at';
    END IF;
END
$$;

-- Session timezone changes affect rendering, not the stored instant.
SET LOCAL TIME ZONE 'UTC';
CREATE TEMP TABLE metadata_epoch ON COMMIT DROP AS
SELECT extract(epoch FROM created_at) AS instant FROM public.paper WHERE uuid = '62000000-0000-0000-0000-000000000001';
SET LOCAL TIME ZONE 'Europe/Berlin';
DO $$
BEGIN
    IF (SELECT extract(epoch FROM created_at) FROM public.paper WHERE uuid = '62000000-0000-0000-0000-000000000001')
       IS DISTINCT FROM (SELECT instant FROM metadata_epoch) THEN
        RAISE EXCEPTION 'Timezone changed the stored instant';
    END IF;
END
$$;

ROLLBACK;
\echo 'Record metadata tests passed.'
