{ lib, stdenvNoCC }:

stdenvNoCC.mkDerivation {
  pname = "harbordesk";
  version = "1.0.8";

  # Static Linux x86_64 binary copied from D:\Gitea\HarborDesk\bin\harbordesk-linux-amd64
  # (CGO_ENABLED=0, embedded web UI). Current SHA-256:
  # 49332650bad5f9bfd1d41681fbbcd5ce2cd99a027f7b19a5a5ffcfd3f4deb842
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
