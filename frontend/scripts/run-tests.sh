#!/usr/bin/env bash
# Runs every frontend test: each tests/**/tsconfig*.json is compiled into its own
# output directory and every compiled *.test.js runs once under node --test.
set -euo pipefail

cd "$(dirname "$0")/.."

out_dir="${TEST_OUT_DIR:-$(mktemp -d)}"
# Compiled tests live outside the project, so node must be told where node_modules is.
export NODE_PATH="$PWD/node_modules"

configs=(tests/tsconfig.json tests/testdata/tsconfig.*.json)
failed_configs=()
for config in "${configs[@]}"; do
  name="$(basename "$config" .json)"
  echo "compile $config"
  # tsc still emits on type errors: record the config and keep going, so one run shows every failure.
  # The base tests/tsconfig.json sets no jsx, yet some of its tests import components.
  if ! npx tsc -p "$config" --jsx react-jsx --outDir "$out_dir/$name"; then
    failed_configs+=("$config")
  fi
done

# A test file can be included by several configs: run its first compiled copy only.
declare -A seen
tests=()
while IFS= read -r file; do
  base="$(basename "$file")"
  if [[ -z "${seen[$base]:-}" ]]; then
    seen[$base]=1
    tests+=("$file")
  fi
done < <(find "$out_dir" -path '*/tests/*.test.js' -not -path '*/node_modules/*' | sort)

echo "run ${#tests[@]} test files"
status=0
node --require "$PWD/scripts/test-setup.cjs" --test "${tests[@]}" || status=$?

if ((${#failed_configs[@]} > 0)); then
  echo "type errors in: ${failed_configs[*]}" >&2
  status=1
fi
exit "$status"
