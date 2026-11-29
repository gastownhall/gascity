# Pack cache pruning

Pruning reads reference sources, lock pins and cache entries under the same cache
lock that covers removal: exclusive for apply, shared for a dry run. Keep registry
selection inside that boundary. City locks cover the combined root and rig import
closure; suspended cities remain reference sources. Rollback policy belongs to the
caller, which supplies explicit protected lock files.

Validate every protected lock before deleting anything. Missing or invalid
protected locks refuse the pass. Immediately before each eligible removal, inspect
live process cwd, file descriptors and mappings. Incomplete inspection retains the
entry with a cause, including on platforms without a supported inspector. Process
inspection is a snapshot, not a lease against subsequent unrelated process opens.

Receipts distinguish reference, protected-lock, age and process retention. A failed
removal stays `would-prune` with `removal_error` and contributes no freed bytes;
return the partial receipt together with the error. Live-use subprocess fixtures
use the test binary with explicit readiness and cleanup; inject inspection failures
in unit tests.
