#!/bin/bash

set -euo pipefail

# Get latest version changes only: the section of the first version
# (## 0.33.0), after ## Unreleased, up to the next version
sed -n '/^## [v0-9]/,$p' docs/changelog.md | sed '1d;/^## /Q' > release-changelog.md
