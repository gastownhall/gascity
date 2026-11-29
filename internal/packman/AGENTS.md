# Pack cache pruning

Pruning reads reference sources, lock pins and cache entries under the same cache
lock that covers removal: exclusive for apply, shared for a dry run. Keep registry
selection inside that boundary. City locks cover the combined root and rig import
closure; suspended cities remain reference sources. Rollback policy belongs to the
caller, which supplies explicit protected lock files.

Validate every protected lock before deleting anything. Missing or invalid
protected locks refuse the pass. Take one process snapshot under the cache lock after classification and before
removals. Inspect cwd, file descriptors and mappings for processes the caller can
inspect. Permission-denied processes owned by another UID are counted by UID in
the receipt; root has no exemption. Other incomplete inspection retains entries
with a cause, including on unsupported platforms. Other mount namespaces are out
of scope. The snapshot is not a lease against subsequent unrelated process opens.

Receipts distinguish reference, protected-lock, age and process retention. A failed
removal stays `would-prune` with `removal_error` and contributes no freed bytes;
return the partial receipt together with the error. Live-use subprocess fixtures
use the test binary with explicit readiness and cleanup; inject inspection failures
in unit tests.
