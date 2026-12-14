# scripts

- `bootstrap/`: install steps that run on the node during setup
- `build/`: generators that build dashboard and installer artifacts
- `ci/`: helpers the CI workflows call, such as change detection
- `dev/`: developer tools for local work and pull requests
- `docs/`: scripts that build or check the documentation
- `ha/`: vendoring and rendering for the Home Assistant integration
- `icons/`: icon catalogue tooling
- `release/`: changelog generation, mirror publishing and release checks
- `tests/`: shell and Python tests for the scripts
- `version/`: version bumps and prerelease sync

New scripts belong in one of these folders, not in the root of `scripts/`.
