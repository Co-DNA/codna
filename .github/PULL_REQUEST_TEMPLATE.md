**What this changes, and why**

<!-- Link the issue for a feature or a behaviour change. -->

**How it was checked**

<!-- Which tests ran, counted (CONTRIBUTING.md, "Running the tests"), and what you tried by hand. -->

- [ ] `gofmt` and `go vet` are clean
- [ ] Tests cover the change, and were counted, not only reported `ok`
- [ ] A change to `db/queries/` comes with `sqlc generate`'s output
- [ ] A schema change is a new migration that keeps the previous release working
- [ ] The docs say what the code now does: `docs/features.md` for a feature, `make docs` for a setting, command or tool, the record in `docs/adr/` for a decision
- [ ] `CHANGELOG.md` has a line under Unreleased, if someone running CoDNA would notice
- [ ] Every commit is signed off (`git commit -s`)
