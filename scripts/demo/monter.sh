#!/bin/sh
# Montage v5 sur le nœud : lourd --navigateur --sans-deps --secrets DEPOT_URL sh scripts/demo/monter.sh
# Attend scripts/demo/media/ : p-*.png et c-*.png (planches.sh), brut.webm (prise.sh), oauth.mkv, coupes.txt.
# coupes.txt, une ligne par plan de la console : « bandeau début fin arrêt_sur_image » (secondes de la prise brute).
# Flou : les autres comptes Google sont à l'écran jusqu'à l'image 132 de la prise, l'écran suivant commence à la 133.
# Les chargements entre deux écrans restent hors des plans.
set -u
cd /tmp && npm i -s --no-audit --no-fund ffmpeg-static@5 >/dev/null 2>&1; cd "$OLDPWD/scripts/demo/media" || exit 2
F=/tmp/node_modules/ffmpeg-static/ffmpeg; T=$(mktemp -d); : > "$T/liste"; n=10
E="-an -r 30 -c:v libx264 -preset medium -crf 18 -pix_fmt yuv420p -video_track_timescale 15360"
plan() { n=$((n+1)); echo "file '$T/$n.mp4'" >> "$T/liste"; }
fixe() { plan; $F -v error -y -loop 1 -framerate 30 -t "$2" -i "$1" -vf scale=1920:1080,setsar=1 $E "$T/$n.mp4" || exit 2; }
fixe p-titre.png 4; fixe p-csv1.png 6; fixe p-csv2.png 4.5
plan; $F -v error -y -ss 5.0 -t 9.2 -i oauth.mkv -loop 1 -framerate 30 -t 20 -i p-oauth.png -filter_complex "[0:v]fps=30,crop=520:760:16:0,split[a][b];[b]crop=500:320:0:440,boxblur=18:2[c];[a][c]overlay=0:440:enable=lte(n\,133),scale=-2:900,pad=1920:1080:(ow-iw)/2:22:color=0x2b1c5c,fps=30,loop=loop=75:size=1:start=225,setpts=N/30/TB[d];[d][1:v]overlay=0:0:shortest=1,setsar=1[v]" -map "[v]" $E "$T/$n.mp4" || exit 2
while read -r c a b h; do [ -n "$c" ] || continue; plan
  $F -nostdin -v error -y -i brut.webm -loop 1 -framerate 30 -t 60 -i "c-$c.png" -filter_complex "[0:v]fps=30,trim=$a:$b,setpts=PTS-STARTPTS,fps=30,tpad=stop_mode=clone:stop_duration=$h[x];[x][1:v]overlay=0:0:shortest=1,setsar=1[v]" -map "[v]" $E "$T/$n.mp4" || exit 2
done < coupes.txt
fixe p-gmail1.png 4; fixe p-gmail2.png 4.5; fixe p-gmail3.png 5
$F -v error -y -f concat -safe 0 -i "$T/liste" -c copy -movflags +faststart "$T/out.mp4" || exit 2
echo "SHA256 $(sha256sum "$T/out.mp4" | cut -c1-64)"
curl -fsS -T "$T/out.mp4" "$DEPOT_URL" && echo "DEPOSE" || { echo "DEPOT EN ECHEC"; exit 2; }
