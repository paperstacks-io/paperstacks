# ADR 0001 — Papers, stacks and sharing

- **Status** Proposed
- **Date** 2026-12-15

## Context

Paperstacks lets people organize research (papers) in stacks (a collection of papers) and share
stacks with others.

A **Paper** is a scientific paper a person collects and manages. A **Stack**
is a collection of papers that its owner can organize and share. A person's
library consists of all the papers they own, including those outside any stack.

Two people can collect the same paper independently. Paperstacks needs to
recognize that paper across libraries while keeping each person's files,
corrections and sharing choices under their control. This ADR describes that
behavior. Entity boundaries, identifiers and database design are left to
future technical decisions.

## Decisions

### 1. Paper identity

Paperstacks recognizes the same scientific paper across personal libraries.
Each person manages their own copy independently. A match grants no access
to anyone else's library and reveals nothing about who else has the paper.

### 2. Independent library entries and revocable access

Saving a shared paper adds it to the recipient's library or reuses their
existing copy. The recipient can organize the paper, add notes and upload a
PDF. Saving does not copy the sender's files. If the sender withdraws access,
the recipient keeps their paper and personal data. Access to the sender's
files depends on the remaining permissions described in decision 10.

### 3. Canonical metadata with personal overrides

Paperstacks maintains canonical bibliographic metadata for each paper.
Users can override individual fields on their own papers. A canonical update
flows through to every field without an override. Resetting an override
restores the current canonical value. Personal corrections stay private and
cannot change another user's citation.

### 4. Deterministic matching and assisted deduplication

Paperstacks automatically matches papers when a normalized DOI or another
recognized identifier matches unambiguously. Users can also add papers
without a DOI. If no reliable match exists, Paperstacks accepts the paper
and allows duplicates to be resolved later.

Similar titles, authors, years or extracted text can suggest a match.
Uncertain matches require confirmation before merging. Suggestions must
protect other users' library privacy. Identical file contents can be detected
separately from matching papers.

### 5. Related papers and versions

Independently citable versions can be distinct papers. Paperstacks records
how they relate, for example when a journal article follows a preprint or a
correction refers to an earlier article. A similar title alone is insufficient
to merge two papers.

Different files can represent the same paper. Decision 12 limits the types
and number of files each person can keep for it.

### 6. Explicit personal library membership

**All my papers** lists the signed-in user's active papers, including entries
without a PDF or a stack. Uploading, importing, manually creating or explicitly
saving a paper adds it to the library. Viewing a paper, receiving access
or following a stack does not.

A paper can appear only once in a person's active library. Adding it again
reuses the existing entry. A paper can belong to any number of the owner's
stacks. Removing it from a stack or deleting the stack preserves the paper.

### 7. Single-owner stacks with read-only sharing

Each stack has one owner. Only that owner can edit the stack, and every paper
in it must belong to that owner. Readers can save individual papers or
make an independent copy of the stack using their own library entries.
Copying a stack grants no additional file permissions. Collaborative editing
is outside the scope of this decision.

### 8. Stack visibility and individual access

Owners choose a stack's visibility and can invite individual readers.

| Visibility | Who can view the stack | Discoverable |
| --- | --- | --- |
| Private | Owner and explicitly invited users | No |
| Unlisted | Anyone with a valid sharing link | No |
| Public | Anyone, including anonymous visitors | Yes |

Owners can grant and revoke individual access and regenerate or disable
sharing links. Revoking an invitation removes that grant only. A public stack,
for example, remains readable by everyone. File access also requires the
owner's explicit choice under decisions 9 and 10.

### 9. Explicit document sharing

Readers of a stack can see canonical bibliographic metadata and external links by default.
Uploaded PDFs, annotated PDFs, extracted full text, personal notes and metadata
overrides are private by default. Owners must explicitly select documents to
share. Sharing an original PDF does not implicitly share its annotated copy
or extracted text.

### 10. Stack-specific document permissions

The owner chooses which documents to expose in each stack. Access requires
at least one stack where the reader can view the stack, the paper is still a
member and the owner has enabled sharing for that document.

Removing the paper or disabling document sharing in one stack removes that
access path. Other qualifying stacks continue to grant access. Individual
invitations apply to stacks. Direct document grants and standalone document
sharing links are outside scope.

### 11. User-scoped file deduplication

Use SHA-256 to store identical bytes once per owner. Different users keep
independent physical copies, even when their files are identical. Extraction
results can be reused within the same user's library. A stored file can be
removed only after its last reference within that library is gone.

### 12. Fixed document types for now

For now, each user can keep one original PDF, one annotated PDF and one
extracted full text per paper. All three are optional.

Replacing a file supersedes the previous file without retaining version
history. Replacing the original PDF invalidates its extracted full text.
Multiple files of the same type are deferred.

### 13. Soft deletion and recovery

Deleting a paper moves it to trash, removes it from active stacks and
immediately revokes document access through that paper. Other users' saved
entries remain intact. Users can restore a paper during a configurable
recovery period. After expiry, permanently delete the entry and remove files
that no remaining references require. The recovery period's default duration
remains open.

### 14. Retention of shared bibliographic metadata

Paperstacks keeps verified bibliographic metadata even after the last user
removes the paper from their library. Unverified metadata becomes eligible
for cleanup when nothing depends on it, including papers in trash and
relationships between papers. Retaining metadata does not by itself make
a paper discoverable.

Paperstacks tracks the source and verification status of metadata. The
verification workflow is outside this ADR.

### 15. Global search of verified papers

Users can search the catalog of verified papers by title, authors, DOI and
year, view bibliographic metadata and save a paper to their library. Search
results reveal neither private library membership nor personal files.
Community recommendations and exploration of links between papers are deferred.

## Consequences

- Ownership determines which papers appear in a library, even without stacks.
  The one-active-entry rule also applies during restoration and duplicate
  resolution.
- When migrating existing data, the same paper appearing in several users'
  stacks does not establish that each user owns the attached files.
- File downloads must check current permissions. A saved paper or
  an earlier successful download cannot establish ongoing access. Revocation
  cannot recall copies a reader already downloaded.
- User-scoped storage consumes more space than global deduplication but lets
  each owner manage deletion and recovery independently.

## Example

Alice includes one paper in a public reading list and a private stack shared
with Bob. She enables the original PDF only in the private stack. Anyone can
see the citation in the public list. Bob can also read the PDF and save the
paper to his library.

When Alice removes Bob's invitation, he keeps his paper and personal notes.
He can still see the public citation. Since the public list does not expose
the PDF, he can no longer retrieve Alice's file through Paperstacks.
