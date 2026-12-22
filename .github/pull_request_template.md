## Summary

<!-- What changes, and why? -->

## Related issue

<!-- Closes #... -->

## Testing

- [ ] `go build ./...`
- [ ] `go vet ./...`
- [ ] `go test -count=1 ./...`
- [ ] `make build`
- [ ] `./scripts/smoke.sh <test-project>` (if the UI, bd parsing, or service changed)

## Security and read-only impact

<!-- Does this touch `bd --readonly`, the registry, HTTP routes, host/origin
checks, untrusted content rendering, or the launchd installer? If not, say
"none". -->

## Checklist

- [ ] I added or updated tests for behavior changes.
- [ ] I updated documentation where needed.
- [ ] Vendored dependencies and `THIRD_PARTY_NOTICES.md` are in sync (if `go.mod` changed).
- [ ] Commits are signed off (`git commit -s`, DCO).
- [ ] I agree my contribution is licensed under Apache-2.0.
