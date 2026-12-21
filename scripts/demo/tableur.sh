#!/bin/bash
# Capture RÉELLE d'un CSV ouvert dans LibreOffice Calc (écran virtuel, profil jetable, interface anglaise).
# Usage : tableur.sh <fichier.csv> <sortie.png>. Copie identique du fichier importé, jamais modifiée.
set -u
OUT=$2; P=$(mktemp -d); mkdir "$P/f"; CSV="$P/f/$(basename "$1")"; cp "$1" "$CSV" && cmp "$1" "$CSV" || exit 2 # copie au bit près : le verrou de LibreOffice reste hors du dépôt
 N=$((90 + RANDOM % 400))
Xvfb ":$N" -screen 0 1920x1080x24 >/dev/null 2>&1 & X=$!
export DISPLAY=":$N" LANG=en_US.UTF-8 LC_ALL=C.UTF-8 LANGUAGE=en
sleep 1
nice -n 19 soffice "-env:UserInstallation=file://$P/profil" --norestore --nologo --nofirststartwizard --calc \
  "--infilter=CSV:44,34,76,1,1/2/2/2/3/2/4/2/5/2/6/2/7/2" "--accept=socket,host=127.0.0.1,port=$((20000+N));urp;" "$CSV" >/dev/null 2>&1 & O=$!
python3 - "$((20000+N))" <<'PY'
import sys, time, uno
from com.sun.star.beans import PropertyValue
r = uno.getComponentContext().ServiceManager.createInstance("com.sun.star.bridge.UnoUrlResolver")
for _ in range(45):
    try:
        ctx = r.resolve(f"uno:socket,host=127.0.0.1,port={sys.argv[1]};urp;StarOffice.ComponentContext")
        doc = ctx.ServiceManager.createInstanceWithContext("com.sun.star.frame.Desktop", ctx).getCurrentComponent()
        if doc and hasattr(doc, "Sheets"): break
    except Exception: pass
    time.sleep(1)
else:
    sys.exit("LibreOffice injoignable")
c = doc.CurrentController; s = c.ActiveSheet
s.Columns.OptimalWidth = True
c.ZoomType, c.ZoomValue = 3, 170
d = ctx.ServiceManager.createInstanceWithContext("com.sun.star.frame.DispatchHelper", ctx)
v = PropertyValue(); v.Name, v.Value = "SpellOnline", False
d.executeDispatch(c.Frame, ".uno:SpellOnline", "", 0, (v,))
c.Frame.ContainerWindow.setPosSize(0, 0, 1920, 1080, 15)
c.select(s.getCellByPosition(4, 1))
print("lignes de donnees:", s.createCursor() and (lambda k: (k.gotoEndOfUsedArea(False), k.RangeAddress.EndRow)[1])(s.createCursor()))
PY
R=$?; sleep 3; import -window root "$OUT"; kill $O $X 2>/dev/null; wait $O $X 2>/dev/null; rm -rf "$P"; exit $R
