# file-storage Specification

## Purpose

A single folder tree of small files that the owner can browse, upload to, download from, reorganise and prune.

## Requirements

### Requirement: Paths
Every entry SHALL have an absolute path of `/`-separated names. A name SHALL be 1–255 bytes of valid UTF-8 without `/`, NUL or control characters, and SHALL NOT be `.` or `..`. The root `/` always exists and cannot be renamed or deleted.

#### Scenario: Invalid name rejected
- **WHEN** a request names a folder `a/../b` or a file `..`
- **THEN** the server responds 400 and nothing changes

#### Scenario: Root is fixed
- **WHEN** a request deletes or moves `/`
- **THEN** the server responds 400

### Requirement: List a folder
The server SHALL list a folder's direct children, folders first, then files, each by name, with size and modification time for files.

#### Scenario: Listing
- **WHEN** the owner opens `/browse/docs`
- **THEN** the page lists the folders and files directly inside `/docs`

#### Scenario: Missing folder
- **WHEN** the owner opens a folder that does not exist
- **THEN** the server responds 404

### Requirement: Upload
The owner SHALL be able to upload one or more files into a folder in one request, by file picker or drag-and-drop. Missing ancestor folders are created. A request body over the configured limit (default 100 MB) SHALL be refused with 413 and store nothing from the oversized file.

#### Scenario: Upload creates the file
- **WHEN** the owner uploads `a.txt` into `/notes`
- **THEN** `/notes/a.txt` exists with the uploaded bytes, size and content type

#### Scenario: Name taken
- **WHEN** the owner uploads `a.txt` into `/notes` where `/notes/a.txt` exists, without asking to replace
- **THEN** the server responds 409 and the existing file is unchanged

#### Scenario: Replace
- **WHEN** the owner uploads onto an existing file and asks to replace it
- **THEN** the file has the new bytes and its share links keep working

#### Scenario: Name taken by a folder
- **WHEN** the owner uploads `x` into `/` where folder `/x` exists
- **THEN** the server responds 409, even when asking to replace

### Requirement: Download
The owner SHALL be able to download any file with its original name and bytes.

#### Scenario: Download
- **WHEN** the owner requests `/raw/notes/a.txt`
- **THEN** the response is the file's bytes with `Content-Disposition: attachment` and the file's name

### Requirement: Create folder
The owner SHALL be able to create an empty folder.

#### Scenario: New folder
- **WHEN** the owner creates `/photos/2026`
- **THEN** the folder exists, with `/photos` created if it was missing

#### Scenario: Exists
- **WHEN** the owner creates a folder whose path is already taken
- **THEN** the server responds 409

### Requirement: Move and rename
The owner SHALL be able to move or rename a file or folder to a new path. Moving a folder moves everything inside it. Moving never copies bytes.

#### Scenario: Rename a file
- **WHEN** the owner moves `/a.txt` to `/b.txt`
- **THEN** `/b.txt` has the bytes `/a.txt` had and `/a.txt` no longer exists

#### Scenario: Move a folder
- **WHEN** the owner moves `/docs` to `/archive/docs`
- **THEN** every entry under `/docs` is now under `/archive/docs`

#### Scenario: Into itself
- **WHEN** the owner moves `/docs` to `/docs/sub`
- **THEN** the server responds 400

#### Scenario: Target taken
- **WHEN** the target path already exists
- **THEN** the server responds 409 and nothing moves

### Requirement: Delete
The owner SHALL be able to delete a file, or a folder together with everything inside it. Deleting a file also ends its share links.

#### Scenario: Delete a folder
- **WHEN** the owner deletes `/old`
- **THEN** `/old` and everything under it are gone and their bytes are removed from storage
