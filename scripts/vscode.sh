#!/usr/bin/env bash
# Packs the VS Code extension and installs it. Pass --pack to only make the file.
set -euo pipefail

src=$(cd "$(dirname "$0")/../vscode" && pwd)
data=${XDG_DATA_HOME:-$HOME/.local/share}/joypad
out=$data/joypad.vsix
mkdir -p "$data"
python3 -I - "$src" "$out" <<'PY'
import json, pathlib, sys, zipfile
src, out = map(pathlib.Path, sys.argv[1:])
p = json.loads((src / "package.json").read_text())
manifest = f'''<?xml version="1.0" encoding="utf-8"?>
<PackageManifest Version="2.0.0" xmlns="http://schemas.microsoft.com/developer/vsx-schema/2011">
<Metadata><Identity Language="en-US" Id="{p["name"]}" Version="{p["version"]}" Publisher="{p["publisher"]}"/>
<DisplayName>{p["displayName"]}</DisplayName><Description xml:space="preserve">{p["description"]}</Description>
<Properties><Property Id="Microsoft.VisualStudio.Code.Engine" Value="{p["engines"]["vscode"]}"/></Properties></Metadata>
<Installation><InstallationTarget Id="Microsoft.VisualStudio.Code"/></Installation><Dependencies/>
<Assets><Asset Type="Microsoft.VisualStudio.Code.Manifest" Path="extension/package.json" Addressable="true"/></Assets>
</PackageManifest>'''
types = '''<?xml version="1.0" encoding="utf-8"?>
<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"><Default Extension="json" ContentType="application/json"/><Default Extension="js" ContentType="application/javascript"/><Default Extension="css" ContentType="text/css"/><Default Extension="svg" ContentType="image/svg+xml"/><Default Extension="vsixmanifest" ContentType="text/xml"/></Types>'''
with zipfile.ZipFile(out, "w", zipfile.ZIP_DEFLATED) as z:
    z.writestr("extension.vsixmanifest", manifest)
    z.writestr("[Content_Types].xml", types)
    for f in sorted(src.rglob("*")):
        if f.is_file():
            z.write(f, "extension/" + f.relative_to(src).as_posix())
PY
echo "Packed $out"
[[ ${1:-} == --pack ]] && exit
command -v code >/dev/null || { echo "vscode.sh: the code command was not found; install the file above from the Extensions view" >&2; exit 1; }
code --install-extension "$out"
echo "Reload open VS Code windows to use it."
