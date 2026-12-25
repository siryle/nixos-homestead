{ lib, stdenvNoCC }:

stdenvNoCC.mkDerivation {
  pname = "harbordesk";
  version = "1.1.9";

  # Static Linux x86_64 binaries copied from D:\Gitea\HarborDesk\bin\
  # (webview branch, classic sidebar UI, CGO_ENABLED=0, embedded web UI). Current SHA-256:
  # harbordesk-linux-amd64:           fb58ac7da16445d84385cc15aace79d1be1cf2946fe911fe489b11f787ac099d
  # harbordesk-syshelper-linux-amd64: 6c073e9625a92c8d75f9bc5287ceeac12b0b4e2c6beec493078c78d48b53ae3a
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
