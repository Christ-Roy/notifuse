#!/bin/sh
# v4 : prise OAuth recadrée sur la fenêtre Google, seuls les autres comptes floutés ; l'écran « Veridian wants access »
# est figé 2,5 s (image 225, 12,5 s de la prise) pour rester plus de 4 s à l'image.
# Tournage puis montage sur le nœud (lourd --navigateur --sans-deps --secrets LIEN_SESSION sh scripts/demo/tourner.sh).
# Sortie : captures (base64) et la vidéo finale en lignes base64 de 76 caractères avec son SHA-256.
set -u
D=$PWD; M=$(mktemp -d)
cd /tmp && npm i -s --no-audit --no-fund playwright-core@1.57 ffmpeg-static@5 >/dev/null 2>&1
DEMO_OUT=$M NODE_PATH=/tmp/node_modules node "$D/scripts/demo/gmail_usage_video.mjs" || exit $?
[ -s "$M/partA.webm" ] || { echo "PAS DE VIDEO BRUTE"; exit 2; }
DEBUT=$(cat "$M/debut.txt" 2>/dev/null || echo 0)
# v4 : l'attente de l'envoi réel (coupe.txt, secondes depuis le début de l'enregistrement) est retirée.
SEL=""; if [ -s "$M/coupe.txt" ]; then set -- $(cat "$M/coupe.txt"); A=$(awk "BEGIN{print $1-$DEBUT}"); B=$(awk "BEGIN{print $2-$DEBUT}"); SEL="select=not(between(t\\,$A\\,$B)),setpts=N/30/TB,"; fi
O="$D/scripts/demo/media/oauth.mkv"; [ -s "$O" ] || { echo "PRISE OAUTH ABSENTE (scripts/demo/media/oauth.mkv)"; exit 2; }
N="fps=30,scale=1920:1080:force_original_aspect_ratio=decrease,pad=1920:1080:(ow-iw)/2:(oh-ih)/2,format=yuv420p,setsar=1"
/tmp/node_modules/ffmpeg-static/ffmpeg -v error -y \
  -loop 1 -t 4 -i "$D/scripts/demo/intro.png" -loop 1 -t 3.5 -i "$D/scripts/demo/etape1.png" -ss 5.0 -t 9.5 -i "$O" \
  -ss "$DEBUT" -i "$M/partA.webm" -loop 1 -t 7 -i "$D/scripts/demo/reception.png" \
  -filter_complex "[0:v]$N[a];[1:v]$N[b];[2:v]crop=520:760:16:0,split[o1][o2];[o2]crop=500:320:0:440,boxblur=18:2[ob];[o1][ob]overlay=0:440:enable=between(t\,0\,5.4),scale=-2:1000,pad=1920:1080:(ow-iw)/2:(oh-ih)/2:color=0x1f1147,fps=30,loop=loop=75:size=1:start=225,format=yuv420p,setsar=1[c];[3:v]fps=30,${SEL}setpts=PTS/1.2,$N[d];[4:v]$N[e];[a][b][c][d][e]concat=n=5:v=1:a=0[v]" \
  -map "[v]" -c:v libx264 -preset medium -crf 22 -movflags +faststart "$M/out.mp4" || exit 2
echo "SHA256 $(sha256sum "$M/out.mp4" | cut -c1-64)"
# 20/12 : le journal de lourd coupe ou déplace des lignes longues ; chaque ligne est numérotée et la vidéo encodée légère (au-delà de ~3 Mo de base64, le journal de lourd perd des lignes : 26 746 manquantes sur 53 000 le 20/12),
# le décodeur garde une copie intacte de chaque numéro et vérifie le SHA-256.
echo "TAILLE $(wc -c < "$M/out.mp4")"
# 20/12 : le journal de lourd perd des lignes (14 505 sur 59 000 pour 2,7 Mo) : la vidéo part par HTTP vers un récepteur
# temporaire du bastion (DEPOT_URL, jeton dans le chemin, passé en secret), empreinte vérifiée à l'arrivée.
[ -n "${DEPOT_URL:-}" ] || { echo "DEPOT_URL absent"; exit 2; }
curl -fsS -T "$M/out.mp4" "$DEPOT_URL" && echo "DEPOSE" || { echo "DEPOT EN ECHEC"; exit 2; }
