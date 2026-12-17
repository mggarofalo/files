# share-links Specification

## Purpose

Let the owner give one file to someone without a login, through a link that can expire and be revoked.

## Requirements

### Requirement: Create a share link
The owner SHALL be able to create a share link for a file, optionally expiring after a chosen duration. The link's URL contains a random token of at least 256 bits; the server stores only a hash of it and shows the URL once.

#### Scenario: Create
- **WHEN** the owner shares `/a.pdf` for 7 days
- **THEN** the server returns a URL `<public URL>/s/<token>` and lists the link with its expiry on the file's page

### Requirement: Use a share link
Anyone with a valid share link SHALL be able to download the file without logging in. The response is an attachment with the file's current name and bytes and the same safe headers as other byte responses.

#### Scenario: Valid link
- **WHEN** someone requests `/s/<token>` for a live link
- **THEN** the response is 200 with the file as an attachment

#### Scenario: Unknown, expired or revoked
- **WHEN** someone requests `/s/<token>` for a token that never existed, has expired, or was revoked
- **THEN** the server responds 404 with no detail about which

#### Scenario: File moved
- **WHEN** the shared file has been renamed or moved
- **THEN** the link still downloads it under its new name

### Requirement: Revoke
The owner SHALL be able to revoke a share link; a revoked link stops working at once. Deleting the file revokes all its links.

#### Scenario: Revoke
- **WHEN** the owner revokes a link
- **THEN** the next request with that token gets 404
