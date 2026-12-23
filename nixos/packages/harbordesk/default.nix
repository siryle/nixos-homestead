{ lib, stdenvNoCC }:

stdenvNoCC.mkDerivation {
  pname = "harbordesk";
  version = "0.7.2";

  # Static Linux x86_64 binary copied from D:\Gitea\HarborDesk\bin\harbordesk-linux-amd64
  # (CGO_ENABLED=0, embedded web UI). Current SHA-256:
  # cff6ec4752073e5244e8fb805cf5ca81a670b10f41a07b6d196e48c7ce8d6116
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
