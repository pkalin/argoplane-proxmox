# Contributing

Pull requests are squashed, so the title of the pull request becomes the commit and an entry in the changelog. It follows [Conventional Commits](https://www.conventionalcommits.org), for example `feat(ui): link a machine back to its cluster`. CI checks the title. Allowed types: `feat`, `fix`, `perf`, `docs`, `build`, `ci`, `chore`, `refactor`, `test`, `style`.

Run the checks with `go test ./...` in `backend` and `npm ci && npm test && npm run build` in `ui`.

## Release

1. Draft the section of the new version with [git-cliff](https://git-cliff.org) and edit it for readers:

   ```bash
   git-cliff --unreleased --tag v0.2.0 --prepend CHANGELOG.md
   ```

2. Set the version in `ui/package.json`, `ui/package-lock.json`, `examples/values.yaml` and `README.md`. Merge this as `chore(release): 0.2.0`.
3. Tag the merge commit `v0.2.0` and push the tag. The workflow scans, publishes and signs the images, then creates the GitHub release from the changelog. Without a section for the version it stops before anything is published. A tag such as `v0.2.0-rc.1` uses the section of 0.2.0 and makes a pre-release.
