{ lib, buildGoModule, buildNpmPackage, go, fetchurl }:

let
  version = lib.strings.trim (builtins.readFile ./src/VERSION);
  # go.mod requires this patch release; the project-pinned Nixpkgs has 1.27.4.
  compiler = go.overrideAttrs (_: {
    version = "1.27.5";
    src = fetchurl {
      url = "https://go.dev/dl/go1.27.5.src.tar.gz";
      sha256 = "72b8bac669666b1a72706f0703babf8936f316183afd4cdc479adb2a59b34779";
    };
  });
  source = lib.cleanSourceWith {
    name = "source";
    src = ./src;
    # Keep scripts/ because web/test/version.test.mjs imports ../../scripts/bump-version.mjs.
    filter = path: type:
      let
        name = baseNameOf path;
        rel = lib.removePrefix (toString ./src + "/") path;
      in
      !(builtins.elem name [ ".git" "node_modules" "bin" "data" "coverage" "result" ".version-state.json" ])
      && !(builtins.elem rel [ "deploy" "docs" ])
      && !(lib.hasPrefix "deploy/" rel)
      && !(lib.hasPrefix "docs/" rel)
      && !(lib.hasSuffix ".tsbuildinfo" name);
  };
  frontend = buildNpmPackage {
    pname = "harbordesk-web";
    inherit version;
    src = source;
    sourceRoot = "source/web";
    npmDepsHash = "sha256-X74r85qHHKpXZu415ZrvrsnyWXpyffwfSOwXzpwFfew=";
    preBuild = ''
      chmod -R u+w ../internal/webui
      mkdir -p ../internal/webui/dist
    '';
    doCheck = true;
    checkPhase = ''
      runHook preCheck
      npm test
      runHook postCheck
    '';
    installPhase = ''
      runHook preInstall
      mkdir -p "$out"
      cp -r ../internal/webui/dist/. "$out/"
      runHook postInstall
    '';
  };
in
(buildGoModule.override { go = compiler; }) {
  pname = "harbordesk";
  inherit version;
  src = source;
  vendorHash = "sha256-1SBYs6UuV+V+gcu0Y3Qb+DTFXJdxd9/fkQU4U6WpqUo=";
  subPackages = [ "cmd/harbordesk" "cmd/harbordesk-syshelper" ];
  env.CGO_ENABLED = 0;
  ldflags = [ "-s" "-w" ];
  preBuild = ''
    rm -rf internal/webui/dist
    mkdir -p internal/webui/dist
    cp -r ${frontend}/. internal/webui/dist/
  '';
  # Run offline unit tests; integration tests needing live Docker, SMB and host services run separately.
  doCheck = true;
  checkPhase = ''
    runHook preCheck
    go test -count=1 \
      ./internal/syshelper \
      ./internal/stackpier \
      ./internal/cron \
      ./internal/httpx \
      ./internal/webui \
      ./internal/workspace \
      ./internal/fileshelf/... \
      ./internal/server \
      ./cmd/harbordesk-syshelper \
      ./cmd/harbordesk
    runHook postCheck
  '';
  passthru = { inherit frontend; };
  meta = {
    description = "HarborDesk NAS workbench (FileShelf + StackPier + syshelper)";
    mainProgram = "harbordesk";
    platforms = [ "x86_64-linux" ];
  };
}
