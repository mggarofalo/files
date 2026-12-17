# file-preview Specification

## Purpose

Let the owner look at common file types in the browser without letting uploaded content run script on the app's origin.

## Requirements

### Requirement: Preview page
Opening a file SHALL show a page with its details and, for previewable types, an inline preview: images (PNG, JPEG, GIF, WebP, AVIF, SVG), PDF, audio and video the browser plays, and text (shown escaped, first 256 KB).

#### Scenario: Image preview
- **WHEN** the owner opens a PNG
- **THEN** the page shows the image

#### Scenario: Text preview
- **WHEN** the owner opens a text file containing `<script>`
- **THEN** the page shows the text literally and no script runs

#### Scenario: Other types
- **WHEN** the owner opens a ZIP file
- **THEN** the page offers a download and no preview

### Requirement: Safe byte responses
Every response carrying stored bytes SHALL send `X-Content-Type-Options: nosniff` and a `Content-Security-Policy` that sandboxes the document (except PDF, which instead forbids script and plugins from other origins). Bytes SHALL be served inline only when asked and only for the previewable types; otherwise they are an attachment.

#### Scenario: Uploaded HTML
- **WHEN** an HTML file is requested inline
- **THEN** it is served as an attachment with a sandboxing CSP

#### Scenario: SVG inline
- **WHEN** an SVG is requested inline
- **THEN** it is served with `Content-Security-Policy` containing `sandbox`, so embedded script does not run
