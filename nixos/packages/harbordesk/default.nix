{ lib, stdenvNoCC }:

stdenvNoCC.mkDerivation {
  pname = "harbordesk";
  version = "0.7.6";

  # Static Linux x86_64 binary copied from D:\Gitea\HarborDesk\bin\harbordesk-linux-amd64
  # (CGO_ENABLED=0, embedded web UI). Current SHA-256:
  # 4ec8635d78bcdfe7522483b94343b2a3714a43b991b37a403274c61ec61c9106
  src = ./harbordesk-linux-amd64;

  dontUnpack = true;
  dontConfigure = true;
  dontBuild = true;
  dontPatchELF = true;
  dontStrip = true;

  installPhase = ''
    runHook preInstall
    install -Dm755 "$src" "$out/bin/harbordesk"
    runHook postInstall
  '';

  meta = {
    description = "HarborDesk NAS workbench (FileShelf + StackPier + Linky)";
    mainProgram = "harbordesk";
    platforms = [ "x86_64-linux" ];
  };
}
