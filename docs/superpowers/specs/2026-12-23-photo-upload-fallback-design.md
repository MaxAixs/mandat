# Photo uploads that survive a cloud storage outage

Date: 2026-12-23. Status: requested by the user in chat ("if the cloud storage goes down, load from the computer and return a
warning, not an error").

## Problem

The browser uploads article photos straight to Cloudflare R2. When R2 is down, or refuses the browser (the bucket has no
CORS rule), the photo is lost with «помилка мережі», and covers and ad cards cannot be saved.

## Decisions

- **A second way for a photo.** When the direct upload fails or makes no progress for 20 s, the browser sends the same file
  to the site's server. The author sees a warning beside the photo instead of an error; the photo is used as usual.
- **The server tries R2 itself first.** So a missing CORS rule no longer stops uploads. If R2 fails there too, the server
  keeps the photo.
- **Kept in PostgreSQL** (`media_files`), not on the disk: a release recreates the app container and does not update the
  server's Compose file, so files on its disk would be lost. The database is already persistent. Photos are kept there only
  until R2 works again.
- **One wrapper around R2** (`internal/storage/fallback`) serves covers, article photos and ad cards alike. After a failure R2
  is not tried for a minute, so a save with ten photos does not wait for ten timeouts.
- **A photo kept by the server has the address `<SITE_BASE_URL>/media/<key>`.** The server answers it from the database, or
  redirects to R2 once the photo has moved there, so the address never changes and articles need no rewriting. Its key gets a
  random suffix, so it cannot meet another file's name in R2.
- **Moved to R2 in the background** every minute; unclaimed uploads are removed after a day.
- **A deletion survives an outage too.** Its key is queued in PostgreSQL (`media_deletions`) until R2 has removed the file, so
  no deleted photo stays public.
- Without `SITE_BASE_URL` there is no address to serve from, and R2 is used alone as before.

## Limits

- Videos (up to 500 MB) still need R2 and report an error without it.
- Photos already stored in R2 are not shown while R2 itself is unreachable; renaming one or copying it from the archive fails.
- Without `SITE_BASE_URL` or a working database nothing is kept.
