#!/usr/bin/env bash
# Puts an `unzip` on the PATH of the next steps of a Windows job (DEVDESK-1057).
#
#   bash .github/scripts/windows-unzip-path.sh
#
# jdx/mise-action extracts the mise archive on Windows by running `unzip <zip> -d <dir>`, looked up on
# the PATH of the runner. The windows-2025-vs2026 image of 2026-12-13 no longer has an unzip there, so the
# action failed, mise was never installed and no test ran. This adds ONE folder of the job's own to
# GITHUB_PATH, holding only `unzip.cmd`, which hands the archive to the tar of Windows
# (%SystemRoot%\System32\tar.exe, bsdtar, which reads zip). It does not put Git for Windows' usr/bin ahead
# of the PATH: that folder holds a `find`, a `sort`, a `link` and others that would shadow the Windows
# programs of every later step and test. It downloads nothing.
set -euo pipefail

shim="$RUNNER_TEMP/unzip-shim"
mkdir -p "$shim"
# The action's call is `unzip <zip> -d <dir>`: %1 is the archive, %3 the folder.
printf '@if not exist "%%~3" mkdir "%%~3"\r\n@"%%SystemRoot%%\\System32\\tar.exe" -xf "%%~1" -C "%%~3"\r\n' > "$shim/unzip.cmd"
cygpath -w "$shim" >> "$GITHUB_PATH"
echo "unzip on PATH: $shim/unzip.cmd, which extracts with the tar of Windows"
