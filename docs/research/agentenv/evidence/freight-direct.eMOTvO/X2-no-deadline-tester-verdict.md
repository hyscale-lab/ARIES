# X2 tester verdict

**PASS — local checks only.** The exact X2 kit manifest SHA-256 is `8c038a91f3dcc758931e40f4e437e9a043531827468575c8bb1cd2fcbb04072c`. Its `checkpoint.py` SHA-256 is `a56492287b6747d155140de9c8498c2a3df5c04fb0fb04abb2dd43003a196811`.

- `sha256sum --strict --quiet -c sha256sums` passed. Comparing X1 and X2 manifests shows only `checkpoint.py` changed. The runner is unchanged; its digest is `a14157174c2346239eabf0b7fb8758c51ff6ac3f70101d16a1343ba3c8ffcfbc`.
- Focused test against X1 failed the 10 direct-mode subtests. Against X2, all 20 subtests passed. These cover elapsed deadlines at both checks, both direct modes, progress vetoes, noncandidate behavior, missing next request, final checkpoint, and existing modes.
- `python3 -B -m unittest -v test_checkpoint test_freight_release` passed all 12 tests. These include trace/lineage, no-publication, source ownership, progress, and release guards.
- `git diff --check 9fbc1a0 HEAD` passed.

No repository files were changed. This does not qualify a native run.
