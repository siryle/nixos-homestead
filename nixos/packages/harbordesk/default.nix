{ lib, stdenvNoCC }:

stdenvNoCC.mkDerivation {
  pname = "harbordesk";
  version = "1.1.9";

  # Static Linux x86_64 binaries copied from D:\Gitea\HarborDesk\bin\
  # (CGO_ENABLED=0, embedded web UI). Current SHA-256:
  # harbordesk-linux-amd64:           abc69ca5706c8cc16fcfc0791dbb7f741056140f6771383900b588c6f645d804
  # harbordesk-syshelper-linux-amd64: a06a2a604bab16b75fd8becbbf4b147baaa559c6e81b56bcd3138ff8bded5243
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
    description = "HarborDesk NAS workbench (FileShelf + StackPier + syshelper)";
    mainProgram = "harbordesk";
    platforms = [ "x86_64-linux" ];
  };
}
