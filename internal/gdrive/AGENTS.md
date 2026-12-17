# internal/gdrive/

Owns downloading one publicly shared Google Drive file (`FileID`,
`Download`), including the virus-scan confirmation form. It does not
know about chapters, PDFs' contents or where the bytes are written.

## Invariants
- `driveHosts` is the one list of Drive hosts. Site adapters call
  `IsHost` rather than keeping their own copy.
- A Drive 403 is not Cloudflare. The fetcher reports every 403 as
  `fetcher.ErrCloudflareExpired` (or `fetcher.ErrSiteRefused` when the
  run reads through `fetcher.ForbiddenAsRefusal`); `Download`
  **replaces** either with `ErrDriveRefused` and never wraps it, so
  `errors.Is(err, fetcher.ErrCloudflareExpired)` is false. Otherwise
  `FetchChapterImages`, `UpdateAll` and the MCP error mapping would
  abort the run as token expiry.
- Every non-PDF answer is `ErrDriveRefused` (a failure of that one
  file, retried next run). Other fetch errors, such as a cancelled
  context, keep their chain and are not refusals.
- The confirmation form is followed only to an `https` Drive host.
- A link's `resourcekey` is sent on both the first request and the
  form request; older shared files are refused without it.

## Traps
- `%PDF` may sit a few bytes into the body; it is accepted anywhere in
  the first 1024 bytes, and the body is returned unchanged.
- Fixtures and tests use Drive hosts only, never a manga site's host.
