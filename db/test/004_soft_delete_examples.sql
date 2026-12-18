-- Examples for the soft deletion mechanism introduced in 003_soft_delete.sql.
-- Replace the UUID placeholders with actual IDs.

-- ---------------------------------------------------------------------------
-- SOFT DELETE
-- ---------------------------------------------------------------------------

-- Soft-delete a paper.
-- The extra predicate makes the operation idempotent and preserves the
-- timestamp of the first deletion.
UPDATE public.paper
SET deleted_at = now()
WHERE uuid = '00000000-0000-0000-0000-000000000001'
  AND deleted_at IS NULL;

-- Soft-delete a stack.
UPDATE public.stack
SET deleted_at = now(),
    updated_at = now()
WHERE uuid = '00000000-0000-0000-0000-000000000002'
  AND deleted_at IS NULL;

-- ---------------------------------------------------------------------------
-- RESTORE
-- ---------------------------------------------------------------------------

-- Restore a paper.
UPDATE public.paper
SET deleted_at = NULL
WHERE uuid = '00000000-0000-0000-0000-000000000001'
  AND deleted_at IS NOT NULL;

-- Restore a stack.
UPDATE public.stack
SET deleted_at = NULL,
    updated_at = now()
WHERE uuid = '00000000-0000-0000-0000-000000000002'
  AND deleted_at IS NOT NULL;

-- ---------------------------------------------------------------------------
-- EXCLUDE SOFT-DELETED ENTRIES
-- ---------------------------------------------------------------------------

-- All active papers.
SELECT *
FROM public.paper
WHERE deleted_at IS NULL;

-- One active paper by UUID.
SELECT *
FROM public.paper
WHERE uuid = '00000000-0000-0000-0000-000000000001'
  AND deleted_at IS NULL;

-- All active stacks.
SELECT *
FROM public.stack
WHERE deleted_at IS NULL;

-- All active stacks owned by one user.
SELECT *
FROM public.stack
WHERE owner_external_id = 'example-user'
  AND deleted_at IS NULL;

-- Active papers contained in an active stack.
-- Both entities are checked so neither a deleted stack nor a deleted paper is
-- exposed by the relation table.
SELECT p.*
FROM public.stack_paper AS sp
JOIN public.stack AS s
  ON s.uuid = sp.uuid_stack
JOIN public.paper AS p
  ON p.uuid = sp.uuid_paper
WHERE s.uuid = '00000000-0000-0000-0000-000000000002'
  AND s.deleted_at IS NULL
  AND p.deleted_at IS NULL;

-- ---------------------------------------------------------------------------
-- Run the Go cleanup command for permanent deletion after 30 days.
-- Direct SQL deletion would leave paper objects in storage.
