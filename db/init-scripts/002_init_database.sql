\set ON_ERROR_STOP on

\connect paperstacks

BEGIN;

SET ROLE app_owner;
SET search_path TO public;

CREATE TABLE public.affiliation (
	key bigint NOT NULL GENERATED ALWAYS AS IDENTITY,
	name text,
	CONSTRAINT affiliation_pk PRIMARY KEY (key)
);

CREATE TABLE public.author (
	key bigint NOT NULL GENERATED ALWAYS AS IDENTITY,
	name_middle text,
	name_first text,
	name_last text,
	orcid text,
	key_affiliation bigint,
	CONSTRAINT author_pk PRIMARY KEY (key)
);

COMMENT ON TABLE public.author IS E'Contains the basic information of an author';

ALTER TABLE public.author ADD CONSTRAINT affiliation_fk
FOREIGN KEY (key_affiliation)
REFERENCES public.affiliation (key)
ON DELETE SET NULL ON UPDATE CASCADE;

CREATE INDEX author_key_affiliation_idx ON public.author (key_affiliation);

CREATE TYPE public.paper_type AS ENUM (
	'journal-article',
	'conference-article',
	'book',
	'book-chapter',
	'thesis',
	'report',
	'dataset',
	'webpage'
);

CREATE TYPE public.publication_status AS ENUM (
	'draft',
	'submitted',
	'under_review',
	'accepted',
	'rejected',
	'camera_ready',
	'published',
	'preprint',
	'withdrawn'
);

CREATE TABLE public.app_user (
	external_id text NOT NULL,
	email text NOT NULL,
	orcid text,
	created_at timestamptz NOT NULL DEFAULT now(),
	updated_at timestamptz NOT NULL DEFAULT now(),
	CONSTRAINT app_user_pk PRIMARY KEY (external_id),
	CONSTRAINT app_user_email_uq UNIQUE (email)
);

COMMENT ON TABLE public.app_user IS
E'Represents a user identified by the external authentication provider';

CREATE TABLE public.paper (
	uuid uuid NOT NULL,
	doi text,
	title text,
	title_short text,
	publication_year smallint,
	publication_month smallint,
	publication_day smallint,
	paper_type public.paper_type,
	publication_status public.publication_status,
	publication_status_timestamp timestamptz,
	abstract text,
	keywords text[],
	storage_key_pdf text,
	storage_key_annotated_pdf text,
	storage_key_fulltext_tei text,
	created_at timestamptz NOT NULL DEFAULT statement_timestamp(),
	updated_at timestamptz NOT NULL DEFAULT statement_timestamp(),
	created_by text REFERENCES public.app_user (external_id) ON DELETE SET NULL ON UPDATE CASCADE,
	updated_by text REFERENCES public.app_user (external_id) ON DELETE SET NULL ON UPDATE CASCADE,
	CONSTRAINT paper_doi_uq UNIQUE (doi),
	CONSTRAINT paper_pk PRIMARY KEY (uuid),
	CONSTRAINT paper_publication_year_ck CHECK (publication_year IS NULL OR publication_year >= 1),
	CONSTRAINT paper_publication_month_ck CHECK (publication_month IS NULL OR publication_month BETWEEN 1 AND 12),
	CONSTRAINT paper_publication_day_ck CHECK (publication_day IS NULL OR publication_day BETWEEN 1 AND 31),
	CONSTRAINT paper_publication_month_year_ck CHECK (publication_month IS NULL OR publication_year IS NOT NULL),
	CONSTRAINT paper_publication_day_month_ck CHECK (publication_day IS NULL OR publication_month IS NOT NULL)
);

COMMENT ON TABLE public.paper IS E'Represents a paper with optional associated files';

CREATE TABLE public.stack (
	uuid uuid NOT NULL,
	name text NOT NULL,
	owner_external_id text NOT NULL,
	is_public boolean NOT NULL DEFAULT false,
	created_at timestamptz NOT NULL DEFAULT statement_timestamp(),
	updated_at timestamptz NOT NULL DEFAULT statement_timestamp(),
	created_by text REFERENCES public.app_user (external_id) ON DELETE SET NULL ON UPDATE CASCADE,
	updated_by text REFERENCES public.app_user (external_id) ON DELETE SET NULL ON UPDATE CASCADE,
	CONSTRAINT stack_pk PRIMARY KEY (uuid)
);

COMMENT ON TABLE public.stack IS
E'Represents a named collection of papers owned by a user';

ALTER TABLE public.stack ADD CONSTRAINT stack_owner_fk
FOREIGN KEY (owner_external_id)
REFERENCES public.app_user (external_id)
ON DELETE RESTRICT ON UPDATE CASCADE;

CREATE UNIQUE INDEX stack_owner_name_uq
ON public.stack (owner_external_id, lower(name));

CREATE TABLE public.paper_author (
	uuid_paper uuid NOT NULL,
	key_author bigint NOT NULL,
	position integer NOT NULL,
	CONSTRAINT paper_author_pk PRIMARY KEY (uuid_paper, key_author),
	CONSTRAINT paper_author_paper_position_uq UNIQUE (uuid_paper, position)
);

ALTER TABLE public.paper_author ADD CONSTRAINT paper_author_paper_fk
FOREIGN KEY (uuid_paper)
REFERENCES public.paper (uuid)
ON DELETE RESTRICT ON UPDATE CASCADE;

ALTER TABLE public.paper_author ADD CONSTRAINT paper_author_author_fk
FOREIGN KEY (key_author)
REFERENCES public.author (key)
ON DELETE RESTRICT ON UPDATE CASCADE;

CREATE INDEX paper_author_key_author_idx ON public.paper_author (key_author);

CREATE TABLE public.stack_paper (
	uuid_stack uuid NOT NULL,
	uuid_paper uuid NOT NULL,
	CONSTRAINT stack_paper_pk PRIMARY KEY (uuid_stack, uuid_paper)
);

COMMENT ON TABLE public.stack_paper IS
E'Associates papers with stacks';

ALTER TABLE public.stack_paper ADD CONSTRAINT stack_paper_stack_fk
FOREIGN KEY (uuid_stack)
REFERENCES public.stack (uuid)
ON DELETE CASCADE ON UPDATE CASCADE;

COMMENT ON CONSTRAINT stack_paper_stack_fk ON public.stack_paper IS
E'Deleting a stack removes its relationships to papers; the papers remain';

ALTER TABLE public.stack_paper ADD CONSTRAINT stack_paper_paper_fk
FOREIGN KEY (uuid_paper)
REFERENCES public.paper (uuid)
ON DELETE CASCADE ON UPDATE CASCADE;

COMMENT ON CONSTRAINT stack_paper_paper_fk ON public.stack_paper IS
E'Deleting a paper removes its relationships to stacks; the stacks remain';

CREATE INDEX stack_paper_uuid_paper_idx ON public.stack_paper (uuid_paper);

CREATE TABLE public.metadata (
	key bigint NOT NULL GENERATED ALWAYS AS IDENTITY,
	publisher text,
	journal_title text,
	journal_abbrev text,
	book_title text,
	series_title text,
	event_title text,
	event_place text,
	institution text,
	volume text,
	issue text,
	datasource text,
	datasource_timestamp timestamptz,
	reference text[],
	isbn text[],
	issn text[],
	pages text,
	license text,
	copyright text,
	funding text,
	uuid_paper uuid NOT NULL,
	CONSTRAINT metadata_pk PRIMARY KEY (key),
	CONSTRAINT metadata_paper_uq UNIQUE (uuid_paper)
);
COMMENT ON COLUMN public.metadata.volume IS E'volume of publication';
COMMENT ON COLUMN public.metadata.issue IS E'issue of publication';
COMMENT ON COLUMN public.metadata.datasource IS E'url of datasource';
COMMENT ON COLUMN public.metadata.reference IS E'references the paper uses';
COMMENT ON COLUMN public.metadata.journal_title IS E'title of the journal containing the work';
COMMENT ON COLUMN public.metadata.journal_abbrev IS E'abbreviated title of the journal containing the work';
COMMENT ON COLUMN public.metadata.book_title IS E'title of the book or proceedings containing the work';
COMMENT ON COLUMN public.metadata.series_title IS E'title of the series containing the work';
COMMENT ON COLUMN public.metadata.event_title IS E'title of the event associated with the work';
COMMENT ON COLUMN public.metadata.event_place IS E'location of the event associated with the work';
COMMENT ON COLUMN public.metadata.institution IS E'institution associated with a thesis or report';

ALTER TABLE public.metadata ADD CONSTRAINT metadata_paper_fk
FOREIGN KEY (uuid_paper)
REFERENCES public.paper (uuid)
ON DELETE CASCADE ON UPDATE CASCADE;


COMMENT ON COLUMN public.paper.created_at IS 'Database record creation instant; unrelated to publication time.';
COMMENT ON COLUMN public.paper.updated_at IS 'Start of the latest SQL statement updating this row.';
COMMENT ON COLUMN public.paper.created_by IS 'Creating app_user external ID; NULL for unknown/system actors or deleted users.';
COMMENT ON COLUMN public.paper.updated_by IS 'Last editing app_user external ID, supplied on each write; NULL for unknown/system actors or deleted users.';
COMMENT ON COLUMN public.stack.created_at IS 'Database record creation instant.';
COMMENT ON COLUMN public.stack.updated_at IS 'Start of the latest SQL statement updating this row.';
COMMENT ON COLUMN public.stack.created_by IS 'Creating app_user external ID; independent of current stack ownership.';
COMMENT ON COLUMN public.stack.updated_by IS 'Last editing app_user external ID, supplied on each write; NULL for unknown/system actors or deleted users.';

CREATE INDEX paper_created_by_idx ON public.paper (created_by);
CREATE INDEX paper_updated_by_idx ON public.paper (updated_by);
CREATE INDEX stack_created_by_idx ON public.stack (created_by);
CREATE INDEX stack_updated_by_idx ON public.stack (updated_by);

CREATE FUNCTION public.set_record_updated_at()
RETURNS trigger
LANGUAGE plpgsql
SET search_path = pg_catalog, pg_temp
AS $$
BEGIN
    NEW.updated_at := statement_timestamp();
    RETURN NEW;
END;
$$;

CREATE TRIGGER paper_record_updated_at
BEFORE UPDATE ON public.paper
FOR EACH ROW EXECUTE FUNCTION public.set_record_updated_at();

CREATE TRIGGER stack_record_updated_at
BEFORE UPDATE ON public.stack
FOR EACH ROW EXECUTE FUNCTION public.set_record_updated_at();

RESET ROLE;
COMMIT;
