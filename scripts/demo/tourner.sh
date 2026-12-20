#!/bin/sh
# Tournage puis montage sur le nœud (lourd --navigateur --sans-deps --secrets LIEN_SESSION sh scripts/demo/tourner.sh).
# Sortie : captures (base64) et la vidéo finale en lignes base64 de 76 caractères avec son SHA-256.
set -u
D=$PWD; M=$(mktemp -d)
cd /tmp && npm i -s --no-audit --no-fund playwright-core@1.57 ffmpeg-static@5 >/dev/null 2>&1
DEMO_OUT=$M NODE_PATH=/tmp/node_modules node "$D/scripts/demo/gmail_usage_video.mjs" || exit $?
[ -s "$M/partA.webm" ] || { echo "PAS DE VIDEO BRUTE"; exit 2; }
DEBUT=$(cat "$M/debut.txt" 2>/dev/null || echo 0)
O="$D/scripts/demo/media/oauth.mkv"; [ -s "$O" ] || { echo "PRISE OAUTH ABSENTE (scripts/demo/media/oauth.mkv)"; exit 2; }
N="fps=30,scale=1920:1080:force_original_aspect_ratio=decrease,pad=1920:1080:(ow-iw)/2:(oh-ih)/2,format=yuv420p,setsar=1"
/tmp/node_modules/ffmpeg-static/ffmpeg -v error -y \
  -loop 1 -t 4 -i "$D/scripts/demo/intro.png" -loop 1 -t 3.5 -i "$D/scripts/demo/etape1.png" -t 27 -i "$O" \
  -ss "$DEBUT" -i "$M/partA.webm" -loop 1 -t 7 -i "$D/scripts/demo/reception.png" \
  -filter_complex "[0:v]$N[a];[1:v]$N[b];[2:v]$N[c];[3:v]setpts=PTS/1.2,$N[d];[4:v]$N[e];[a][b][c][d][e]concat=n=5:v=1:a=0[v]" \
  -map "[v]" -c:v libx264 -preset medium -crf 22 -movflags +faststart "$M/out.mp4" || exit 2
echo "SHA256 $(sha256sum "$M/out.mp4" | cut -c1-64)"
# 20/12 : le journal de lourd coupe ou déplace des lignes longues ; chaque ligne est numérotée et la vidéo encodée légère (au-delà de ~3 Mo de base64, le journal de lourd perd des lignes : 26 746 manquantes sur 53 000 le 20/12),
# le décodeur garde une copie intacte de chaque numéro et vérifie le SHA-256.
echo "TAILLE $(wc -c < "$M/out.mp4")"
# 20/12 : le journal de lourd perd des lignes (14 505 sur 59 000 pour 2,7 Mo) : la vidéo part par HTTP vers un récepteur
# temporaire du bastion (DEPOT_URL, jeton dans le chemin, passé en secret), empreinte vérifiée à l'arrivée.
[ -n "${DEPOT_URL:-}" ] || { echo "DEPOT_URL absent"; exit 2; }
curl -fsS -T "$M/out.mp4" "$DEPOT_URL" && echo "DEPOSE" || { echo "DEPOT EN ECHEC"; exit 2; }
