{ lib, stdenvNoCC }:

stdenvNoCC.mkDerivation {
  pname = "harbordesk";
  version = "1.1.8";

  # Static Linux x86_64 binaries copied from D:\Gitea\HarborDesk\bin\
  # (CGO_ENABLED=0, embedded web UI). Current SHA-256:
  # harbordesk-linux-amd64:           80141a74c4757b02c4183dcff0749645cc5ca33f51f727bcbb13121b3bec58f4
  # harbordesk-syshelper-linux-amd64: e5d4d1c94312b5d3b5fec5b46b18da58bd0ff000bd1226ba684b15380730eb4b
  srcs = [
    ./harbordesk-linux-amd64
    ./harbordesk-syshelper-linux-amd64
  ];

  dontUnpack = true;
  dontConfigure = true;
  dontBuild = true;
  dontPatchELF = true;
  dontStrip = true;

  installPhase = ''
    runHook preInstall
    install -Dm755 ${./harbordesk-linux-amd64} "$out/bin/harbordesk"
    install -Dm755 ${./harbordesk-syshelper-linux-amd64} "$out/bin/harbordesk-syshelper"
    runHook postInstall
  '';

  meta = {
    description = "HarborDesk NAS workbench (FileShelf + StackPier + Linky + syshelper)";
    mainProgram = "harbordesk";
    platforms = [ "x86_64-linux" ];
  };
}
