# internal/siteresolve/

Owns the mapping from a site kind (stored in the registry entry) to the
adapter and capabilities a run uses, and detecting the kind of a URL.
Callers never construct a site adapter themselves; they call
`siteresolve.For`, or `Resolve` when they have a URL that may be new.

## Invariants
- Kinds are platform names, never hosts or site names. The repo is
  public.
- The empty kind is the original source site; `Stored` keeps it empty
  so old registry entries need no migration.
- An unknown kind is an error. Never fall back to another kind's parser.
- Adapter fields are zero-value safe: the zero value means today's
  source behaviour (comments on, no extra preflight, a 403 is cookie
  expiry). Madara sets `ForbiddenIsRefusal`: the cookie is not for it.
  Comicservice leaves it unset: its pages need their host's own
  `cf_clearance`, so a 403 there is that token expiring.
- `Resolve` trusts the registry (`Known`) only when the entry's URL
  equals the one given; otherwise it fetches the page once and runs
  `Detect`. A failed fetch is an error, never a guess.
- `Detect` needs a `wp-manga` class token for Madara; a `manga_id`
  script variable alone is not enough. Comicservice needs a
  `gOpts.comicId =` assignment. Madara is checked first.
- `For` and `Resolve` take the run's logger and hand it to the adapter,
  so its notes (chapters numbered by position or dropped) reach the
  user in real runs. Any caller whose adapter lists chapters passes a
  logger; nil is only for capability checks, `register`'s detection and
  `discover`'s search.
