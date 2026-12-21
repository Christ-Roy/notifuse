#!/bin/sh
# Prise brute sur le nœud : lourd --navigateur --sans-deps --secrets LIEN_SESSION,DEMO_WS,DEPOT_URL sh scripts/demo/prise.sh
# La vidéo part au récepteur du bastion (DEPOT_URL), empreinte et repères de coupe dans le journal. Montage : monter.sh.
set -u
D=$PWD; M=$(mktemp -d)
cd /tmp && npm i -s --no-audit --no-fund playwright-core@1.57 >/dev/null 2>&1
DEMO_OUT=$M NODE_PATH=/tmp/node_modules node "$D/scripts/demo/gmail_usage_video.mjs" || exit $?
[ -s "$M/partA.webm" ] || { echo "PAS DE VIDEO BRUTE"; exit 2; }
echo "SHA256 $(sha256sum "$M/partA.webm" | cut -c1-64)"
curl -fsS -T "$M/partA.webm" "$DEPOT_URL" && echo "DEPOSE" || { echo "DEPOT EN ECHEC"; exit 2; }
