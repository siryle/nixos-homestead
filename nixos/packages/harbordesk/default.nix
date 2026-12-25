{ lib, stdenvNoCC }:

stdenvNoCC.mkDerivation {
  pname = "harbordesk";
  version = "1.1.7";

  # Static Linux x86_64 binaries copied from D:\Gitea\HarborDesk\bin\
  # (CGO_ENABLED=0, embedded web UI). Current SHA-256:
  # harbordesk-linux-amd64:           cca2f28e5370c8b472c864ab13512b8ac5e0e240e8ce8b0c9e5aaf944d7e28cd
  # harbordesk-syshelper-linux-amd64: d191878421383698248804a3102c3f5e87efe42322fb89596724d0ea3643ec26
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
