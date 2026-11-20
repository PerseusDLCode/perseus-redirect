# perseus-redirect

This service takes over the old Perseus (Perseus 4, "hopper") hostnames. It
answers legacy reading-view URLs with a redirect to the matching edition or
translation on the new static site, MinimumViablePerseus ("MVP"). When the
link is a CTS URN with a passage, it lands on the page holding that passage;
otherwise (or when the passage can't be placed) it lands on the first page.
The design is in MinimumViablePerseus's `docs/redirect-server-plan.md`, which
predates passage landing (see [Landing on the passage](#landing-on-the-passage)).

It is one static Go binary that uses only the standard library. It runs in a
distroless container with no shell and no libc, so there are no third-party
dependencies to keep up to date. Go's compatibility promise means it will
still build years from now.

## What it does with a request

| Request | Response |
|---|---|
| Reading view (`/hopper/text`, `xmlchunk`, `xmltoc`, `/cgi-bin/ptext`, `/hopper/CTS`, `/hopper/query`, `/texts/urn:…`, `/citations/urn:…`, …) that resolves | 302 to MVP |
| Reading view that doesn't resolve | 404 "Perseus has moved" page |
| `/`, `/hopper` | 302 to MVP's home page |
| `/hopper/collection` | 302 to MVP `/collections/` |
| Morphology (`/hopper/morph`, `/cgi-bin/morph`, `morph.jsp`, …) | 302 to the new morph page (`MORPH_URL`), parameters translated (see below) |
| Any other `/hopper/…` or `/cgi-bin/…` tool (`nebrowser`, `entityvote`, `xmlmorph`, `searchresults`, …) | 410 Gone |
| Anything else | 404 |
| More than `RATE_LIMIT` req/s from one client (after a `RATE_BURST` burst) | 429 |
| `/healthz` | JSON status. 503 until a manifest has loaded |

Reading views are matched on the **last** path segment. Crawlers following
relative links generate `/citations/text?doc=…`, `/people/text?doc=…` and so
on, and those are matched too.

## How a request resolves

The resolver is a set of pure functions: `internal/resolve`, plus routing in
`internal/server/route.go`.

1. **Find an identifier** in `doc=`, then `urn=`, then the path. The value
   is percent-decoded up to three times, so double-encoded links work. A CTS
   URN wins over a Perseus id glued onto it. When the `urn:cts:` prefix is
   duplicated, the last one wins.
2. **`Perseus:text:<id>[:subdoc][:passage]`** is looked up in the
   spreadsheet mapping, using the longest matching prefix. So
   `1999.01.0144:speech=21:section=3` finds the `speech=21` row.
   - A bare volume id that the sheet only lists by subdocument resolves to
     its first subdocument.
   - A subdocument the sheet doesn't have stays unresolved. It never falls
     back to a different book.
3. **`Perseus:abo:tlg,0012,001`** names a work. It goes to the work's best
   version. The spreadsheet's majority answer is used first, which covers
   ABOs whose CTS id isn't mechanical, like `phi,0588,001` →
   `phi0588.abo001`. Then the mechanical conversion is tried (`tlg` →
   greekLit, `phi`/`stoa` → latinLit).
4. **CTS URN** (the passage is kept for [landing on it](#landing-on-the-passage)):
   1. exact version;
   2. version family (renumbered `perseus-grc1` → `perseus-grc2`);
   3. another version of the same work **in the same language**. The
      language comes from the spreadsheet row, or from the version id's
      `-grc`/`-lat`/`-eng`;
   4. a work-level URN goes to the work's best version.

   It never falls back to a different language: an English link must not
   land on the Greek.

## Landing on the passage

MVP pre-paginates every text, and pages are cut at different depths per work
(an Iliad page is a run of lines, a Thucydides page one section). So the
passage a link cites is matched against that version's real page boundaries,
which MVP publishes at `/urn:cts:<version>/chunks.json` (the list its own
"jump to citation" box uses). The match is `resolve.FindChunk`, mirroring
`floorChunk` in MVP's `citationJump.js`:

1. a page whose passage is the citation (`4.43.4` → `4.43.4`);
2. else the first page under it (`2.35` → `2.35.1`);
3. else the last page starting at or before it (`1.40` → `1.33`), but only
   within the same top-level division, or between flat line/card numbers.
   A citation in another scheme (Stephanus `514a` against the Republic's
   `book.page` pages) or naming a book the text doesn't have is left
   unplaced, rather than landing on an unrelated page.

A range lands on its start, and a subreference (`@word`) is dropped. The
passage applies to whichever version the URN resolved to, including a
renumbered or same-language fallback. Only CTS URNs carry a passage this way;
`Perseus:text:…:book=1:card=1` still lands on the first page.

`chunks.json` is fetched from the directory `MANIFEST_URL` is in, the first
time a link cites a passage in that version, and cached for an hour (then
refreshed in the background while the old list keeps being served). Fetches
are deduplicated, capped at 8 at a time, and time out after 3s. A version
whose list can't be fetched, or a passage that can't be placed, lands on the
first page: passage landing never turns a redirect into an error.

Stats count these as `<outcome>+passage` (landed on the passage) and
`<outcome>+first-page` (a passage was cited but couldn't be placed), next to
the plain `<outcome>` for links that cite no passage.

## Morphology links

Old `morph.jsp` links (MorphController) are translated into the query that
pdl-morph-server's page reads (`web/src/routes/+page.svelte`). The code is
in `internal/server/morph.go`.

| Old | New | |
|---|---|---|
| `l`, else `lookup` | `word` | `+` is kept as Beta Code's diaeresis, and `%20` becomes `+`, as in the old controller. Non-UTF-8 bytes are read as Latin-1, and UTF-8 that was mis-decoded as Latin-1 is repaired |
| `la`, else `lang` | `language` | `greek`/`grk`/`grc`/`gr` → `grc`; `la`/`lat`/`latin` → `lat`. Absent → `grc`, as before |
| `d` | `document_id` | Resolved through the spreadsheet and manifest to the corpus file id the morph DB keys its frequencies by (`tlg0012.tlg001.perseus-grc2`). Dropped if it doesn't resolve |
| `prior` | `prior_word` | Only when `i` is an integer: the old controller ignored `prior` without `i` |
| `i`, `can` | (dropped) | Parse voting and treebank syntax don't exist in the new server |
| `disp.prefs` cookie | (ignored) | The new page accepts both Beta Code and Unicode |

Either of two cases sends the reader to the bare morph page:
- there's no word (the old controller showed its empty form too);
- the language is one the new server has no data for (Arabic, Old Norse,
  German, …).

If the load balancer sends the morph page's own URL here, the server answers
404 instead of redirecting it to itself.

## Inputs

- **`cts-urns.json`** comes from MVP. It's fetched at start, then every
  `REFRESH_INTERVAL` with conditional GETs.
  - Before swapping in a new copy, the server validates its schema version,
    that every reference resolves, and that every `href` is a root-relative
    path, so the server can't become an open redirect.
  - A manifest with under 90% of the current version count is rejected as a
    probable broken deploy. If the same smaller manifest keeps being served
    for 24 hours, it's accepted, so the server never gets stuck on an old
    copy.
  - The last good copy is kept on disk, so a restart during an MVP outage
    still serves.
- **`data/perseus-mapping.csv`** is exported from the P4 spreadsheet (the
  "Works" and "Reference Works" sheets) and **compiled into the binary**. To
  update it:

  ```sh
  uv run tools/export_mapping.py "P4 ABOs to CTS-URNs.xlsx"
  go run . check-mapping https://<mvp>/cts-urns.json   # what doesn't resolve, plus data problems
  go test ./...                                        # TestEmbeddedMapping pins the problem count
  ```

  Commit, push to `main`, and the hosts pick up the new image within 10
  minutes.

## Measuring coverage

```sh
go run . replay https://<mvp>/cts-urns.json access.log [more.log ...]
```

This replays Combined Log Format files through the router. It prints counts
by outcome, the share of reading-view requests that resolve, and the top
unresolved identifiers. That list is where to look for spreadsheet fixes and
missing corpus texts.

The running server logs the same summary every `STATS_INTERVAL`, instead of
one line per request, so a bot flood can't fill the disk. Set
`LOG_REQUESTS=1` to debug individual requests.

## Configuration (environment)

| Variable | Default | |
|---|---|---|
| `MVP_ORIGIN` | (required) | Public MVP origin that redirects point to, e.g. `https://www.perseus.tufts.edu` |
| `MANIFEST_URL` | `$MVP_ORIGIN/cts-urns.json` | Where to fetch the manifest. Versions' `chunks.json` are fetched from the same directory |
| `MORPH_URL` | `$MVP_ORIGIN/morph` | The new morph page that legacy morph links go to |
| `CACHE_PATH` | `/var/lib/perseus-redirect/cts-urns.json` | Last good manifest |
| `REFRESH_INTERVAL` | `10m` | |
| `REDIRECT_STATUS` | `302` | Switch to `301` once replay coverage is trusted. 301s are cached by browsers and crawlers |
| `RATE_LIMIT` / `RATE_BURST` | `10` / `60` | Per-client token bucket. `RATE_LIMIT=0` disables it |
| `TRUSTED_PROXIES` | (none) | Comma-separated addresses or CIDRs of the load balancer. `X-Forwarded-For` is only believed from these. **Set this if the server sits behind a proxy**, or every client shares one rate-limit bucket |
| `MAX_CONNS` | `1000` | Concurrent connections. Past this, new connections wait in the kernel backlog |
| `LISTEN` | `:8080` | |
| `STATS_INTERVAL` | `15m` | |
| `LOG_REQUESTS` | (off) | `1` logs every request |

Bot defences:
- tight read/write/idle timeouts (slow clients are dropped after 5s);
- a 16 KB header cap;
- the per-client rate limit, whose table is bounded at 100k clients;
- the connection cap.

Every response is a few hundred bytes computed from in-memory maps (after a
version's first passage link, which waits for its `chunks.json`). On a
laptop it serves about 23k redirects/s in about 35 MB of RAM.

## Deployment

The server runs on the CentOS host next to MVP and pdl-morph-server, using
the same pattern:
- CI (`.github/workflows/build.yml`) tests, then pushes
  `ghcr.io/perseusdlcode/perseus-redirect:latest` from `main` (`:staging`
  from `dev`).
- `deploy/cron-deploy.sh` polls that tag every 10 minutes and recreates the
  container when the image digest **or the env file** changes.

To provision the host, use `mvp-deploy`'s `setup-redirect.sh`. On a host
already running MVP and the morph server, it adds this server without
touching them. It writes `~/apps/redirect.env`, adds the cron entry,
deploys, and checks `/healthz`. That README covers the prerequisites, the
load balancer routing, switching to 301s, and removal.

The load balancer must keep routing the new morph page (`/morph`) to the
morph server, and route the legacy paths or hostnames here.

## Layout

```
main.go                     serve | healthcheck | replay | check-mapping
internal/resolve            identifier extraction, resolution, passage matching (pure)
internal/server             routing, HTTP, rate limit, connection cap, stats
internal/manifest           cts-urns.json parse/validate/index, loader with cache
internal/chunks             per-version chunks.json fetch and cache
internal/mapping            spreadsheet CSV loader
internal/replay             access-log replay
data/perseus-mapping.csv    exported spreadsheet (embedded)
tools/export_mapping.py     xlsx -> CSV
deploy/                     compose.yaml, cron-deploy.sh
```
