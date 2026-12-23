{ lib, stdenvNoCC }:

stdenvNoCC.mkDerivation {
  pname = "harbordesk";
  version = "0.7.0";

  # Static Linux x86_64 binary copied from D:\Gitea\HarborDesk\bin\harbordesk-linux-amd64
  # (CGO_ENABLED=0, embedded web UI). Current SHA-256:
  # c57fe557281f774513f26c411b85c97572b27955573465d2231c14575a93a201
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
