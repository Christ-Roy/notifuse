#!/bin/sh
# Tournage puis montage sur le nœud (lourd --navigateur --sans-deps --secrets LIEN_SESSION sh scripts/demo/tourner.sh).
# Sortie : captures (base64) et la vidéo finale en lignes base64 de 76 caractères avec son SHA-256.
set -u
D=$PWD; M=$(mktemp -d)
cd /tmp && npm i -s --no-audit --no-fund playwright-core@1.57 ffmpeg-static@5 >/dev/null 2>&1
DEMO_OUT=$M NODE_PATH=/tmp/node_modules node "$D/scripts/demo/gmail_usage_video.mjs" || exit $?
[ -s "$M/partA.webm" ] || { echo "PAS DE VIDEO BRUTE"; exit 2; }
/tmp/node_modules/ffmpeg-static/ffmpeg -v error -y -i "$M/partA.webm" -loop 1 -t 7 -i "$D/scripts/demo/reception.png" \
  -filter_complex "[0:v]setpts=PTS/1.3,fps=30,scale=1920:1080,format=yuv420p[a];[1:v]fps=30,scale=1920:1080,format=yuv420p[b];[a][b]concat=n=2:v=1:a=0[v]" \
  -map "[v]" -c:v libx264 -preset medium -crf 23 -movflags +faststart "$M/out.mp4" || exit 2
echo "SHA256 $(sha256sum "$M/out.mp4" | cut -c1-64)"
echo "===MP4==="; base64 "$M/out.mp4"; echo "===FINMP4==="
