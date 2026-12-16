\set ON_ERROR_STOP on
\connect paperstacks

BEGIN;
SET LOCAL ROLE app_rw;

INSERT INTO public.app_user (external_id, email)
VALUES ('paper-owner', 'paper-owner@example.invalid');

DO $$
DECLARE
    paper_id uuid := gen_random_uuid();
BEGIN
    BEGIN
        INSERT INTO public.paper (uuid) VALUES (paper_id);
        RAISE EXCEPTION 'Missing paper owner accepted';
    EXCEPTION WHEN not_null_violation THEN
        NULL;
    END;
    BEGIN
        INSERT INTO public.paper (uuid, owner_external_id) VALUES (paper_id, 'unknown-owner');
        RAISE EXCEPTION 'Unknown paper owner accepted';
    EXCEPTION WHEN foreign_key_violation THEN
        NULL;
    END;

    INSERT INTO public.paper (uuid, owner_external_id, doi)
    VALUES (paper_id, 'paper-owner', '10.0000/owner-test');
    INSERT INTO public.paper (uuid, owner_external_id) VALUES (gen_random_uuid(), 'system');
    INSERT INTO public.paper (uuid, owner_external_id, doi)
    VALUES (gen_random_uuid(), 'system', '10.0000/owner-test');
    BEGIN
        INSERT INTO public.paper (uuid, owner_external_id, doi)
        VALUES (gen_random_uuid(), 'system', '10.0000/owner-test');
        RAISE EXCEPTION 'Duplicate DOI accepted for the same owner';
    EXCEPTION WHEN unique_violation THEN
        NULL;
    END;

    UPDATE public.app_user SET external_id = 'renamed-owner' WHERE external_id = 'paper-owner';
    IF NOT EXISTS (SELECT 1 FROM public.paper WHERE uuid = paper_id AND owner_external_id = 'renamed-owner') THEN
        RAISE EXCEPTION 'Paper owner ID change did not cascade';
    END IF;
    BEGIN
        DELETE FROM public.app_user WHERE external_id = 'renamed-owner';
        RAISE EXCEPTION 'Deleted a referenced paper owner';
    EXCEPTION WHEN restrict_violation OR foreign_key_violation THEN
        NULL;
    END;
END
$$;

ROLLBACK;
\echo 'Paper ownership tests passed.'
