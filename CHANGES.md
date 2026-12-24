# UNRELEASED

fix: changed feed settings now apply to stories already stored

- Refetch feeds when stored-item settings change, replacing stored items.
- Failed cache writes leave the feed unchanged.
- Relative links and lead images resolve against the final address.
- Feed titles follow the feed unless overridden.
- `check` rejects invalid windows, timeouts, URLs, unshown feeds, and reserved outputs.
- Self-hosted fonts switch off the default stylesheet.
