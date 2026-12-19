#!/usr/bin/env bash
# Convert AVI/WMV/MPG karaoke videos to MP4 (H.264 + AAC) next to the original.
# Usage: scripts/convert-videos.sh [--dry-run] [--delete-original] <library-dir>
# The original is deleted only with --delete-original, and only after the MP4
# exists and its duration is within 2 seconds of the original.
set -euo pipefail

dry_run=0
delete_original=0
while [[ $# -gt 0 ]]; do
  case "$1" in
    --dry-run) dry_run=1 ;;
    --delete-original) delete_original=1 ;;
    -h|--help) sed -n '2,6p' "$0"; exit 0 ;;
    *) break ;;
  esac
  shift
done
root="${1:?library directory required}"
[[ -d "$root" ]] || { echo "not a directory: $root" >&2; exit 1; }
if [[ $dry_run -eq 0 ]]; then
  command -v ffmpeg >/dev/null && command -v ffprobe >/dev/null || { echo "ffmpeg and ffprobe are required (brew install ffmpeg)" >&2; exit 1; }
fi

duration() { ffprobe -v error -show_entries format=duration -of csv=p=0 "$1"; }

converted=0 skipped=0 failed=0
while IFS= read -r -d '' src; do
  out="${src%.*}.mp4"
  if [[ -e "$out" ]]; then
    skipped=$((skipped + 1))
    continue
  fi
  if [[ $dry_run -eq 1 ]]; then
    echo "would convert: $src"
    converted=$((converted + 1))
    continue
  fi
  tmp="${out%.mp4}.partial.mp4"
  if ffmpeg -nostdin -loglevel error -y -i "$src" -c:v libx264 -crf 23 -preset medium -pix_fmt yuv420p \
      -c:a aac -b:a 128k -movflags +faststart "$tmp"; then
    mv "$tmp" "$out"
    converted=$((converted + 1))
    echo "converted: $out"
    if [[ $delete_original -eq 1 ]]; then
      a=$(duration "$src" || echo 0); b=$(duration "$out" || echo -99)
      if awk -v a="$a" -v b="$b" 'BEGIN{d=a-b; if(d<0)d=-d; exit !(d<=2 && b>0)}'; then
        rm -- "$src"
        echo "deleted original: $src"
      else
        echo "kept original (duration mismatch $a vs $b): $src" >&2
      fi
    fi
  else
    rm -f -- "$tmp"
    failed=$((failed + 1))
    echo "FAILED: $src" >&2
  fi
done < <(find "$root" -type f \( -iname '*.avi' -o -iname '*.wmv' -o -iname '*.mpg' -o -iname '*.mpeg' \) -print0)

echo "converted=$converted skipped=$skipped failed=$failed"
[[ $failed -eq 0 ]]
