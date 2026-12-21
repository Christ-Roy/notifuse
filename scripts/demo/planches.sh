#!/bin/bash
# Plans fixes de la vidéo (1920x1080) : titre, tableurs, captures Gmail, et le bandeau transparent de la prise OAuth.
# Usage : planches.sh <dossier media> ; attend t1.png, t2.png (tableur.sh) et, s'ils y sont, g1.png g2.png g3.png (Gmail).
set -eu
cd "$1"; B=/usr/share/fonts/truetype/liberation/LiberationSans-Bold.ttf; R=/usr/share/fonts/truetype/liberation/LiberationSans-Regular.ttf
bandeau() { # texte -> bandeau.png, le même que celui incrusté dans la console
  convert -background '#1f1147' -fill white -font "$B" -pointsize 28 -gravity center -size 1600x caption:"$1" -trim +repage \
    -bordercolor '#1f1147' -border 30x18 bandeau.png
}
fond() { convert -size 1920x1080 "xc:$1" "$2"; }
convert -size 1920x1080 xc:'#1f1147' -gravity center -fill white -font "$B" -pointsize 76 -annotate +0-110 'Veridian Mail' \
  -font "$R" -pointsize 40 -fill '#d9d2ff' -annotate +0+0 'Demonstration of the Gmail API scope gmail.send' \
  -pointsize 28 -fill '#b8adf0' -annotate +0+80 'Demo workspace, test contacts owned by Veridian' p-titre.png
bandeau 'Step 1/7 · The source file (test data): opt-in, consent date and consent source for every contact'
convert t1.png bandeau.png -gravity south -geometry +0+90 -composite p-csv1.png
bandeau 'Step 1/7 · The second file (test data): one lead from the website contact form, with opt-in'
convert t2.png bandeau.png -gravity south -geometry +0+90 -composite p-csv2.png
bandeau 'Step 2/7 · The user connects their own Gmail: Google consent for gmail.send, “Send email on your behalf”'
convert -size 1920x1080 xc:none bandeau.png -gravity south -geometry +0+24 -composite p-oauth.png
T='Step 7/7 · The email in the user'"'"'s own Gmail Sent folder (Dec 21, 2:24 PM), sent through the Gmail API'
for i in 1 2 3; do [ -s "g$i.png" ] || continue
  bandeau "$T"
  convert -size 1920x1080 xc:'#eef1f8' \( "g$i.png" -resize 1880x \) -gravity center -geometry +0-60 -composite bandeau.png -gravity south -geometry +0+60 -composite "p-gmail$i.png"
done
# Bandeaux de la console : même boîte, posée par-dessus celle de la prise (texte et durée se règlent au montage).
etape() { convert -background '#1f1147' -fill white -font "$B" -pointsize 28 -gravity center -size 880x124 caption:"$2" -gravity center -background '#1f1147' -extent 920x124 boite.png
  convert -size 1920x1080 xc:none boite.png -geometry +285+936 -composite "c-$1.png"; }
etape 3 'Step 3/7 · The same file is imported: 4 rows read, 4 contacts added, opt-in columns included'
etape 4a 'Step 4/7 · The automation: each new contact-form lead receives a thank-you email'
etape 4b 'Step 4/7 · The automation is activated and live'
etape 5a 'Step 5/7 · The contact-form file is imported the same way: 1 row read, 1 contact added'
etape 5b 'Step 5/7 · The lead is now enrolled in the automation (Enrolled: 1)'
etape 6 'Step 6/7 · The automation sent the email from the connected Gmail (Gmail API, users.messages.send)'
rm -f bandeau.png boite.png; ls p-*.png c-*.png
