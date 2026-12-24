{ lib, stdenvNoCC }:

stdenvNoCC.mkDerivation {
  pname = "harbordesk";
  version = "0.9.9";

  # Static Linux x86_64 binary copied from D:\Gitea\HarborDesk\bin\harbordesk-linux-amd64
  # (CGO_ENABLED=0, embedded web UI). Current SHA-256:
  # 8008f169d75af092b7f6759ed887dbe11f725dc5e6cf548e8cfcf0aae04d7563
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
