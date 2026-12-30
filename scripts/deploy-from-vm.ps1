<#
.SYNOPSIS
    One-click release script for nixos-homestead.
    Tries the VMware builder first; if unreachable, falls back to local Linux nix
    or WSL nix. Never builds on the production host.

.DESCRIPTION
    Windows PowerShell 5.1 compatible. Builds nixosConfigurations.<FlakeAttr>.config.system.build.toplevel
    (and optionally packages.x86_64-linux.installerIso), computes the Nix store closure diff
    against production /run/current-system (LF-normalized), uploads only missing store paths
    plus a git bundle to production, checks legacy HarborDesk DB path safety, switches
    configuration, and runs HTTP healthchecks.

.EXAMPLE
    .\scripts\deploy-from-vm.ps1 -DryRun
    .\scripts\deploy-from-vm.ps1 -BuildIso -SkipProd
    .\scripts\deploy-from-vm.ps1 -SudoPasswordFile D:\secrets\prod-sudo.txt
#>

[CmdletBinding()]
param(
    [string]$VmHost = "192.168.80.129",
    [string]$VmUser = "root",
    [string]$VmKey = "D:\VMs\nixos-homelab-validation\validation_ed25519",
    [string]$VmKnownHosts = "D:\VMs\nixos-homelab-validation\known_hosts",
    [string]$ProdHost = "10.10.10.10",
    [string]$ProdUser = "sean",
    [string]$ProdKey = "",
    [string]$ProdKnownHosts = "",
    [string]$FlakeAttr = "homeserver-prod",
    [switch]$BuildIso,
    [switch]$SkipProd,
    [switch]$SkipLegacyDbCheck,
    [switch]$AutoRollback,
    [switch]$DryRun,
    [string]$SudoPasswordFile = "",
    [string[]]$ExportIsoDirs = @("D:\Gitea\nixos-homestead", "D:\VMs\nixos-homelab-validation")
)

Set-StrictMode -Version Latest
$ErrorActionPreference = "Stop"

$ProdRepoPath = "/etc/nixos/nixos-homestead"
$VmRepoPath = "/etc/nixos/nixos-homestead"

function Write-Step {
    param([string]$Message)
    Write-Host ""
    Write-Host "==> $Message" -ForegroundColor Cyan
}

function Write-Info {
    param([string]$Message)
    Write-Host "    $Message"
}

function Write-WarnMsg {
    param([string]$Message)
    Write-Warning $Message
}

function ConvertTo-BashSingleQuoted {
    param([string]$Value)
    if ($null -eq $Value) {
        return "''"
    }
    return "'" + ($Value -replace "'", "'\''") + "'"
}

function Normalize-LF {
    param([string]$Text)
    if ($null -eq $Text) {
        return ""
    }
    return ($Text -replace "`r`n", "`n") -replace "`r", "`n"
}

function Get-SshCommonArgs {
    param(
        [string]$KeyPath,
        [string]$KnownHostsPath,
        [int]$ConnectTimeout = 10
    )
    $sshOpts = @(
        "-o", "BatchMode=yes",
        "-o", "ConnectTimeout=$ConnectTimeout",
        "-o", "ServerAliveInterval=15",
        "-o", "ServerAliveCountMax=4"
    )
    if ($KeyPath -and (Test-Path -LiteralPath $KeyPath)) {
        $sshOpts += @("-i", $KeyPath)
    }
    if ($KnownHostsPath -and (Test-Path -LiteralPath $KnownHostsPath)) {
        $sshOpts += @("-o", "UserKnownHostsFile=$KnownHostsPath", "-o", "StrictHostKeyChecking=yes")
    }
    else {
        $sshOpts += @("-o", "StrictHostKeyChecking=accept-new")
    }
    return $sshOpts
}

function Get-ScpCommonArgs {
    param(
        [string]$KeyPath,
        [string]$KnownHostsPath,
        [int]$ConnectTimeout = 15
    )
    return (Get-SshCommonArgs -KeyPath $KeyPath -KnownHostsPath $KnownHostsPath -ConnectTimeout $ConnectTimeout)
}

function Invoke-Checked {
    param(
        [string]$FilePath,
        [string[]]$Arguments,
        [string]$ErrorMessage
    )
    & $FilePath @Arguments
    if ($LASTEXITCODE -ne 0) {
        throw "$ErrorMessage (exit code $LASTEXITCODE)"
    }
}

function Invoke-Capture {
    param(
        [string]$FilePath,
        [string[]]$Arguments,
        [string]$ErrorMessage
    )
    $output = & $FilePath @Arguments
    if ($LASTEXITCODE -ne 0) {
        throw "$ErrorMessage (exit code $LASTEXITCODE)"
    }
    return ($output -join "`n")
}

function Format-ProcessArg {
    param([string]$Arg)
    if ($Arg.Length -eq 0) {
        return '""'
    }
    if ($Arg -notmatch '[\s"]') {
        return $Arg
    }
    $escaped = $Arg -replace '(\\*)"', '$1$1\"'
    $escaped = $escaped -replace '(\\+)$', '$1$1'
    return '"' + $escaped + '"'
}

function Invoke-ProcessWithStdin {
    param(
        [string]$FilePath,
        [string[]]$Arguments,
        [string]$StdinText,
        [string]$ErrorMessage
    )
    $psi = New-Object System.Diagnostics.ProcessStartInfo
    $psi.FileName = $FilePath
    $psi.Arguments = (($Arguments | ForEach-Object { Format-ProcessArg $_ }) -join " ")
    $psi.UseShellExecute = $false
    $psi.RedirectStandardInput = $true
    $psi.RedirectStandardOutput = $true
    $psi.RedirectStandardError = $true
    $psi.CreateNoWindow = $true
    $utf8NoBom = New-Object System.Text.UTF8Encoding($false)
    $psi.StandardOutputEncoding = $utf8NoBom
    $psi.StandardErrorEncoding = $utf8NoBom

    $proc = New-Object System.Diagnostics.Process
    $proc.StartInfo = $psi
    [void]$proc.Start()

    $stdoutTask = $proc.StandardOutput.ReadToEndAsync()
    $stderrTask = $proc.StandardError.ReadToEndAsync()

    $bytes = $utf8NoBom.GetBytes((Normalize-LF $StdinText))
    $proc.StandardInput.BaseStream.Write($bytes, 0, $bytes.Length)
    $proc.StandardInput.BaseStream.Flush()
    $proc.StandardInput.Close()

    $proc.WaitForExit()
    $stdoutText = $stdoutTask.Result
    $stderrText = $stderrTask.Result

    if ($stdoutText) {
        Write-Host $stdoutText.TrimEnd("`r", "`n")
    }
    if ($stderrText) {
        Write-Host $stderrText.TrimEnd("`r", "`n") -ForegroundColor DarkYellow
    }
    if ($proc.ExitCode -ne 0) {
        throw "$ErrorMessage (exit code $($proc.ExitCode))"
    }
}

function Test-SshHost {
    param(
        [string]$Target,
        [string]$KeyPath,
        [string]$KnownHostsPath
    )
    $sshArgs = Get-SshCommonArgs -KeyPath $KeyPath -KnownHostsPath $KnownHostsPath -ConnectTimeout 5
    $sshArgs += @($Target, "true")
    try {
        & ssh @sshArgs 2>$null | Out-Null
        return ($LASTEXITCODE -eq 0)
    }
    catch {
        return $false
    }
}

function ConvertTo-WslPath {
    param([string]$WindowsPath)
    $resolved = Invoke-Capture -FilePath "wsl" -Arguments @("-e", "wslpath", "-a", $WindowsPath) -ErrorMessage "Failed to convert path for WSL: $WindowsPath"
    return $resolved.Trim()
}

function Test-CommandExists {
    param([string]$Name)
    return ($null -ne (Get-Command $Name -ErrorAction SilentlyContinue))
}

function Invoke-BuilderScript {
    param(
        [string]$Mode,
        [string]$VmTarget,
        [string[]]$VmSshArgs,
        [string]$ScriptContent
    )
    $lf = Normalize-LF $ScriptContent
    if ($Mode -eq "vmware") {
        $sshCmdArgs = @() + $VmSshArgs + @($VmTarget, "bash -s")
        Invoke-ProcessWithStdin -FilePath "ssh" -Arguments $sshCmdArgs -StdinText $lf -ErrorMessage "Remote builder script failed"
    }
    elseif ($Mode -eq "wsl-nix") {
        Invoke-ProcessWithStdin -FilePath "wsl" -Arguments @("-e", "bash", "-s") -StdinText $lf -ErrorMessage "WSL builder script failed"
    }
    else {
        Invoke-ProcessWithStdin -FilePath "bash" -Arguments @("-s") -StdinText $lf -ErrorMessage "Local builder script failed"
    }
}

function Invoke-BuilderCapture {
    param(
        [string]$Mode,
        [string]$VmTarget,
        [string[]]$VmSshArgs,
        [string]$Command
    )
    if ($Mode -eq "vmware") {
        $sshCmdArgs = @() + $VmSshArgs + @($VmTarget, $Command)
        return (Invoke-Capture -FilePath "ssh" -Arguments $sshCmdArgs -ErrorMessage "VMware command failed")
    }
    elseif ($Mode -eq "wsl-nix") {
        return (Invoke-Capture -FilePath "wsl" -Arguments @("-e", "bash", "-lc", $Command) -ErrorMessage "WSL command failed")
    }
    else {
        return (Invoke-Capture -FilePath "bash" -Arguments @("-lc", $Command) -ErrorMessage "Local command failed")
    }
}

# Validate flake attribute
if ($FlakeAttr -notmatch '^[A-Za-z0-9._-]+$') {
    throw "Invalid -FlakeAttr '$FlakeAttr'. Allowed characters: A-Z, a-z, 0-9, '.', '_', '-'."
}

# Ensure required local CLI tools exist
foreach ($tool in @("git", "ssh", "scp")) {
    if (-not (Test-CommandExists $tool)) {
        throw "Required command '$tool' was not found in PATH."
    }
}

# Read sudo password safely if provided (never echoed or logged)
$SudoPassword = $null
if ($SudoPasswordFile) {
    if (-not (Test-Path -LiteralPath $SudoPasswordFile)) {
        throw "Sudo password file not found: $SudoPasswordFile"
    }
    $rawPw = [System.IO.File]::ReadAllText($SudoPasswordFile)
    $SudoPassword = ((Normalize-LF $rawPw).Split("`n")[0])
    if (-not $SudoPassword) {
        throw "Sudo password file is empty: $SudoPasswordFile"
    }
}

$RepoRoot = (Invoke-Capture -FilePath "git" -Arguments @("rev-parse", "--show-toplevel") -ErrorMessage "Not inside a Git repository").Trim()
$Commit = (Invoke-Capture -FilePath "git" -Arguments @("-C", $RepoRoot, "rev-parse", "HEAD") -ErrorMessage "Failed to resolve HEAD commit").Trim()
$ShortCommit = $Commit.Substring(0, [Math]::Min(7, $Commit.Length))

Write-Step "1. Checking Git working tree ($ShortCommit)"
$Dirty = (Invoke-Capture -FilePath "git" -Arguments @("-C", $RepoRoot, "status", "--porcelain") -ErrorMessage "Failed to check git status").Trim()
if ($Dirty) {
    if ($DryRun) {
        Write-WarnMsg "Working tree is dirty (continuing because -DryRun is set; real runs require a clean HEAD)."
    }
    else {
        throw "Git working tree is dirty. Commit or stash changes before running deploy-from-vm.ps1."
    }
}
else {
    Write-Info "Clean HEAD at $Commit"
}

$VmTarget = "$VmUser@$VmHost"
$ProdTarget = "$ProdUser@$ProdHost"
if ($VmKey -and -not (Test-Path -LiteralPath $VmKey)) {
    Write-WarnMsg "VM SSH key file not found: $VmKey (proceeding without -i)"
}
if ($ProdKey -and -not (Test-Path -LiteralPath $ProdKey)) {
    Write-WarnMsg "Production SSH key file not found: $ProdKey (proceeding without -i)"
}
if ($VmKnownHosts) {
    if (-not (Test-Path -LiteralPath $VmKnownHosts)) {
        throw "VM known_hosts file not found: $VmKnownHosts"
    }
}
else {
    Write-WarnMsg "VmKnownHosts is unset; SSH to $VmTarget will use StrictHostKeyChecking=accept-new (TOFU). Pass -VmKnownHosts for strict host-key verification."
}
if ($ProdKnownHosts) {
    if (-not (Test-Path -LiteralPath $ProdKnownHosts)) {
        throw "Production known_hosts file not found: $ProdKnownHosts"
    }
}
elseif (-not $SkipProd) {
    Write-WarnMsg "ProdKnownHosts is unset; SSH to $ProdTarget will use StrictHostKeyChecking=accept-new (TOFU). Pass -ProdKnownHosts for strict host-key verification."
}
$VmSshArgs = Get-SshCommonArgs -KeyPath $VmKey -KnownHostsPath $VmKnownHosts -ConnectTimeout 5
$VmScpArgs = Get-ScpCommonArgs -KeyPath $VmKey -KnownHostsPath $VmKnownHosts -ConnectTimeout 15
$ProdSshArgs = Get-SshCommonArgs -KeyPath $ProdKey -KnownHostsPath $ProdKnownHosts -ConnectTimeout 10
$ProdScpArgs = Get-ScpCommonArgs -KeyPath $ProdKey -KnownHostsPath $ProdKnownHosts -ConnectTimeout 15

Write-Step "2. Selecting builder (VMware first, local/WSL Nix fallback, NEVER production)"
$BuilderMode = ""
if (Test-SshHost -Target $VmTarget -KeyPath $VmKey -KnownHostsPath $VmKnownHosts) {
    $BuilderMode = "vmware"
    Write-Info "Selected builder: VMware ($VmTarget)"
}
else {
    Write-WarnMsg "VMware builder $VmTarget is unreachable; checking local Nix fallbacks..."
    if (Test-CommandExists "nix") {
        $BuilderMode = "local-nix"
        Write-Info "Selected builder: local native nix"
    }
    elseif (Test-CommandExists "wsl") {
        & wsl -e sh -c "command -v nix >/dev/null 2>&1" 2>$null | Out-Null
        if ($LASTEXITCODE -eq 0) {
            $BuilderMode = "wsl-nix"
            Write-Info "Selected builder: WSL nix"
        }
    }
}

if (-not $BuilderMode) {
    Write-Host "ERROR: VMware builder ($VmTarget) is unreachable and no local Nix (native or WSL) was found." -ForegroundColor Red
    Write-Host "ERROR: Refusing to build on production ($ProdHost). Start the VMware builder or install Nix locally/in WSL and retry." -ForegroundColor Red
    exit 1
}

if ($DryRun) {
    Write-Step "Dry-run plan"
    Write-Info "Repo:          $RepoRoot"
    Write-Info "Commit:        $Commit"
    Write-Info "FlakeAttr:     $FlakeAttr"
    Write-Info "BuilderMode:   $BuilderMode"
    Write-Info "BuildIso:      $($BuildIso.IsPresent)"
    if ($BuildIso) {
        Write-Info "ExportIsoDirs: $($ExportIsoDirs -join ', ')"
    }
    Write-Info "SkipProd:      $($SkipProd.IsPresent)"
    Write-Info "AutoRollback:  $($AutoRollback.IsPresent)"
    Write-Info "SkipLegacyDb:  $($SkipLegacyDbCheck.IsPresent)"
    if (-not $SkipProd) {
        Write-Info "ProdTarget:    $ProdTarget ($ProdRepoPath)"
        Write-Info "SudoAuth:      $(if ($SudoPasswordFile) { 'password file (stdin)' } else { 'passwordless/SSH sudo' })"
    }
    Write-Host ""
    Write-Host "Dry run complete. No files were uploaded and no hosts were modified." -ForegroundColor Green
    exit 0
}

$RunId = "$ShortCommit-$(Get-Date -Format 'yyyyMMddHHmmss')-$PID"
$LocalTmpDir = Join-Path ([System.IO.Path]::GetTempPath()) "nixos-deploy-$RunId"
$BuilderWorkDir = "/tmp/deploy-homestead-$RunId"
$ProdTmpDir = "/tmp/deploy-prod-$RunId"
$ProdDirCreated = $false
$BuilderDirCreated = $false

try {
    New-Item -ItemType Directory -Path $LocalTmpDir -Force | Out-Null
    $LocalArchive = Join-Path $LocalTmpDir "nixos-$ShortCommit.tar.gz"
    $LocalBundle = Join-Path $LocalTmpDir "repo-$ShortCommit.bundle"
    $LocalProdClosure = Join-Path $LocalTmpDir "prod-closure.txt"
    $LocalClosureGz = Join-Path $LocalTmpDir "closure-diff.nar.gz"
    $LocalApplySh = Join-Path $LocalTmpDir "apply.sh"

    Write-Step "3. Packaging committed nixos/ archive"
    Invoke-Checked -FilePath "git" -Arguments @("-C", $RepoRoot, "archive", "--format=tar.gz", "-o", $LocalArchive, $Commit, "nixos") -ErrorMessage "git archive failed"
    Write-Info "Archive created: $LocalArchive"

    if (-not $SkipProd) {
        Invoke-Checked -FilePath "git" -Arguments @("-C", $RepoRoot, "bundle", "create", $LocalBundle, "HEAD") -ErrorMessage "git bundle create failed"
        Write-Info "Git bundle created: $LocalBundle"
    }

    Write-Step "4. Uploading source to builder ($BuilderMode) and building $FlakeAttr"
    $ArchiveForBuilder = ""
    if ($BuilderMode -eq "vmware") {
        $BuilderDirCreated = $true
        $qBuilderWork = ConvertTo-BashSingleQuoted $BuilderWorkDir
        Invoke-Checked -FilePath "ssh" -Arguments ($VmSshArgs + @($VmTarget, "mkdir -p $qBuilderWork && chmod 0700 $qBuilderWork")) -ErrorMessage "Failed to create builder temp dir"
        $ArchiveForBuilder = "$BuilderWorkDir/nixos.tar.gz"
        Invoke-Checked -FilePath "scp" -Arguments ($VmScpArgs + @($LocalArchive, "${VmTarget}:$ArchiveForBuilder")) -ErrorMessage "Failed to upload archive to VMware builder"
    }
    elseif ($BuilderMode -eq "wsl-nix") {
        $BuilderDirCreated = $true
        $ArchiveForBuilder = ConvertTo-WslPath -WindowsPath $LocalArchive
    }
    else {
        $BuilderDirCreated = $true
        $ArchiveForBuilder = $LocalArchive
    }

    $PreserveVmHomeserver = ($BuilderMode -eq "vmware" -and $FlakeAttr -eq "homeserver" -and -not $BuildIso)
    $PreserveFlag = if ($PreserveVmHomeserver) { "1" } else { "0" }
    $BuildIsoFlag = if ($BuildIso) { "1" } else { "0" }

    $qBuilderWork = ConvertTo-BashSingleQuoted $BuilderWorkDir
    $qArchiveForBuilder = ConvertTo-BashSingleQuoted $ArchiveForBuilder
    $qFlakeAttr = ConvertTo-BashSingleQuoted $FlakeAttr
    $qPreserveFlag = ConvertTo-BashSingleQuoted $PreserveFlag
    $qBuildIsoFlag = ConvertTo-BashSingleQuoted $BuildIsoFlag
    $qVmRepoPath = ConvertTo-BashSingleQuoted $VmRepoPath

    $BuildScript = @"
set -euo pipefail
WORK=$qBuilderWork
ARCHIVE=$qArchiveForBuilder
FLAKE_ATTR=$qFlakeAttr
PRESERVE_VM_HOMESERVER=$qPreserveFlag
BUILD_ISO=$qBuildIsoFlag
VM_REPO=$qVmRepoPath

mkdir -p "`$WORK" && chmod 0700 "`$WORK"
mkdir -p "`$WORK/src"
tar -xzf "`$ARCHIVE" -C "`$WORK/src"

if [ "`$PRESERVE_VM_HOMESERVER" = "1" ]; then
  for f in hardware-configuration.nix settings.nix; do
    if [ -f "`$VM_REPO/nixos/hosts/homeserver/`$f" ]; then
      cp -p "`$VM_REPO/nixos/hosts/homeserver/`$f" "`$WORK/src/nixos/hosts/homeserver/`$f"
      echo "Preserved VM hosts/homeserver/`$f"
    fi
  done
fi

TOPLEVEL=`$(nix --extra-experimental-features 'nix-command flakes' build --no-link --print-out-paths --no-write-lock-file "path:`$WORK/src/nixos#nixosConfigurations.`${FLAKE_ATTR}.config.system.build.toplevel")
TOPLEVEL=`$(printf '%s\n' "`$TOPLEVEL" | tail -n1)
if [[ ! "`$TOPLEVEL" =~ ^/nix/store/[A-Za-z0-9._+-]+`$ ]]; then
  echo "ERROR: Unexpected toplevel store path from nix build: `$TOPLEVEL" >&2
  exit 1
fi
printf '%s\n' "`$TOPLEVEL" > "`$WORK/toplevel.path"
echo "TOPLEVEL=`$TOPLEVEL"

if [ "`$BUILD_ISO" = "1" ]; then
  ISO_OUT=`$(nix --extra-experimental-features 'nix-command flakes' build --no-link --print-out-paths --no-write-lock-file "path:`$WORK/src/nixos#packages.x86_64-linux.installerIso")
  ISO_OUT=`$(printf '%s\n' "`$ISO_OUT" | tail -n1)
  if [ -f "`$ISO_OUT" ]; then
    ISO_FILE="`$ISO_OUT"
  else
    ISO_FILE=`$(find "`$ISO_OUT" -maxdepth 3 -type f -name '*.iso' | head -n1)
  fi
  if [ -z "`$ISO_FILE" ] || [ ! -f "`$ISO_FILE" ]; then
    echo "ERROR: Built installerIso output did not contain an .iso file: `$ISO_OUT" >&2
    exit 1
  fi
  ISO_NAME=`$(basename "`$ISO_FILE")
  ISO_SHA=`$(sha256sum "`$ISO_FILE" | awk '{print `$1}')
  printf '%s\n' "`$ISO_FILE" > "`$WORK/iso.path"
  printf '%s\n' "`$ISO_NAME" > "`$WORK/iso.name"
  printf '%s\n' "`$ISO_SHA" > "`$WORK/iso.sha256"
  echo "ISO_FILE=`$ISO_FILE"
  echo "ISO_SHA=`$ISO_SHA"
fi
"@
    Invoke-BuilderScript -Mode $BuilderMode -VmTarget $VmTarget -VmSshArgs $VmSshArgs -ScriptContent $BuildScript

    $ToplevelPath = (Invoke-BuilderCapture -Mode $BuilderMode -VmTarget $VmTarget -VmSshArgs $VmSshArgs -Command "cat $(ConvertTo-BashSingleQuoted "$BuilderWorkDir/toplevel.path")").Trim()
    if ($ToplevelPath -notmatch '^/nix/store/[A-Za-z0-9._+-]+$') {
        throw "Unexpected toplevel store path returned by builder: $ToplevelPath"
    }
    Write-Info "Built toplevel: $ToplevelPath"

    if ($BuildIso) {
        Write-Step "5. Exporting and verifying installer ISO"
        $IsoRemotePath = (Invoke-BuilderCapture -Mode $BuilderMode -VmTarget $VmTarget -VmSshArgs $VmSshArgs -Command "cat $(ConvertTo-BashSingleQuoted "$BuilderWorkDir/iso.path")").Trim()
        $IsoName = (Invoke-BuilderCapture -Mode $BuilderMode -VmTarget $VmTarget -VmSshArgs $VmSshArgs -Command "cat $(ConvertTo-BashSingleQuoted "$BuilderWorkDir/iso.name")").Trim()
        $IsoExpectedSha = (Invoke-BuilderCapture -Mode $BuilderMode -VmTarget $VmTarget -VmSshArgs $VmSshArgs -Command "cat $(ConvertTo-BashSingleQuoted "$BuilderWorkDir/iso.sha256")").Trim().ToLowerInvariant()

        $LocalIsoPartial = Join-Path $LocalTmpDir "$IsoName.partial"
        $LocalIso = Join-Path $LocalTmpDir $IsoName

        if ($BuilderMode -eq "vmware") {
            Invoke-Checked -FilePath "scp" -Arguments ($VmScpArgs + @("${VmTarget}:$IsoRemotePath", $LocalIsoPartial)) -ErrorMessage "Failed to download ISO from VMware builder"
        }
        elseif ($BuilderMode -eq "wsl-nix") {
            $WslDest = ConvertTo-WslPath -WindowsPath $LocalIsoPartial
            Invoke-Checked -FilePath "wsl" -Arguments @("-e", "cp", "-f", $IsoRemotePath, $WslDest) -ErrorMessage "Failed to copy ISO from WSL"
        }
        else {
            Copy-Item -LiteralPath $IsoRemotePath -Destination $LocalIsoPartial -Force
        }

        $ActualSha = (Get-FileHash -LiteralPath $LocalIsoPartial -Algorithm SHA256).Hash.ToLowerInvariant()
        if ($ActualSha -ne $IsoExpectedSha) {
            throw "ISO SHA-256 mismatch! Expected $IsoExpectedSha, got $ActualSha"
        }
        Move-Item -LiteralPath $LocalIsoPartial -Destination $LocalIso -Force
        Write-Info "Verified ISO SHA-256: $ActualSha"

        $ShaFileContent = "$ActualSha  $IsoName`n"
        $Utf8NoBom = New-Object System.Text.UTF8Encoding($false)
        foreach ($dir in $ExportIsoDirs) {
            if (-not $dir) {
                continue
            }
            if (-not (Test-Path -LiteralPath $dir)) {
                New-Item -ItemType Directory -Path $dir -Force | Out-Null
            }
            $DestIso = Join-Path $dir $IsoName
            $DestIsoTmp = "$DestIso.tmp"
            $DestSha = "$DestIso.sha256"
            $DestShaTmp = "$DestSha.tmp"
            Copy-Item -LiteralPath $LocalIso -Destination $DestIsoTmp -Force
            Move-Item -LiteralPath $DestIsoTmp -Destination $DestIso -Force
            [System.IO.File]::WriteAllText($DestShaTmp, $ShaFileContent, $Utf8NoBom)
            Move-Item -LiteralPath $DestShaTmp -Destination $DestSha -Force
            Write-Info "Exported ISO to $DestIso (+ .sha256)"
        }
    }

    if (-not $SkipProd) {
        Write-Step "6. Deploying closure diff and git bundle to production ($ProdTarget)"
        $ProdReachable = Test-SshHost -Target $ProdTarget -KeyPath $ProdKey -KnownHostsPath $ProdKnownHosts
        if (-not $ProdReachable) {
            throw "Cannot reach production host $ProdTarget via SSH (BatchMode)."
        }

        $PrevSystem = ""
        if ($AutoRollback) {
            $PrevSystem = (Invoke-Capture -FilePath "ssh" -Arguments ($ProdSshArgs + @($ProdTarget, "readlink -f /run/current-system")) -ErrorMessage "Failed to capture current system path for rollback").Trim()
            if ($PrevSystem -notmatch '^/nix/store/[A-Za-z0-9._+-]+$') {
                throw "Unexpected current system path for rollback: $PrevSystem"
            }
            Write-Info "Captured rollback baseline: $PrevSystem"
        }

        # Query production /run/current-system closure and normalize line endings to LF.
        $ProdClosureRaw = Invoke-Capture -FilePath "ssh" -Arguments ($ProdSshArgs + @($ProdTarget, "nix-store -qR /run/current-system")) -ErrorMessage "Failed to query production closure"
        $ProdClosureLF = (Normalize-LF $ProdClosureRaw)
        $Utf8NoBom = New-Object System.Text.UTF8Encoding($false)
        [System.IO.File]::WriteAllText($LocalProdClosure, $ProdClosureLF.TrimEnd("`n") + "`n", $Utf8NoBom)

        $ProdClosureForBuilder = ""
        if ($BuilderMode -eq "vmware") {
            $ProdClosureForBuilder = "$BuilderWorkDir/prod-closure.txt"
            Invoke-Checked -FilePath "scp" -Arguments ($VmScpArgs + @($LocalProdClosure, "${VmTarget}:$ProdClosureForBuilder")) -ErrorMessage "Failed to upload prod closure list to VMware builder"
        }
        elseif ($BuilderMode -eq "wsl-nix") {
            $ProdClosureForBuilder = ConvertTo-WslPath -WindowsPath $LocalProdClosure
        }
        else {
            $ProdClosureForBuilder = $LocalProdClosure
        }

        $qToplevelPath = ConvertTo-BashSingleQuoted $ToplevelPath
        $qProdClosureForBuilder = ConvertTo-BashSingleQuoted $ProdClosureForBuilder
        $DiffScript = @"
set -euo pipefail
WORK=$qBuilderWork
TOPLEVEL=$qToplevelPath
PROD_LIST=$qProdClosureForBuilder

tr -d '\r' < "`$PROD_LIST" | sed '/^[[:space:]]*$/d' | LC_ALL=C sort -u > "`$WORK/prod.sorted"
nix-store -qR "`$TOPLEVEL" | tr -d '\r' | sed '/^[[:space:]]*$/d' | LC_ALL=C sort -u > "`$WORK/target.sorted"
comm -23 "`$WORK/target.sorted" "`$WORK/prod.sorted" > "`$WORK/diff.paths"
MISSING_COUNT=`$(wc -l < "`$WORK/diff.paths" | tr -d '[:space:]')
printf '%s\n' "`$MISSING_COUNT" > "`$WORK/diff.count"
echo "Missing store paths to transfer: `$MISSING_COUNT"
if [ "`$MISSING_COUNT" -gt 0 ]; then
  tr '\n' '\0' < "`$WORK/diff.paths" | xargs -0 nix-store --export | gzip -1 > "`$WORK/closure-diff.nar.gz"
else
  : > "`$WORK/closure-diff.nar.gz"
fi
"@
        Invoke-BuilderScript -Mode $BuilderMode -VmTarget $VmTarget -VmSshArgs $VmSshArgs -ScriptContent $DiffScript

        $MissingCount = (Invoke-BuilderCapture -Mode $BuilderMode -VmTarget $VmTarget -VmSshArgs $VmSshArgs -Command "cat $(ConvertTo-BashSingleQuoted "$BuilderWorkDir/diff.count")").Trim()
        Write-Info "Missing store paths: $MissingCount"

        if ([int]$MissingCount -gt 0) {
            if ($BuilderMode -eq "vmware") {
                Invoke-Checked -FilePath "scp" -Arguments ($VmScpArgs + @("${VmTarget}:$BuilderWorkDir/closure-diff.nar.gz", $LocalClosureGz)) -ErrorMessage "Failed to download closure diff from VMware builder"
            }
            elseif ($BuilderMode -eq "wsl-nix") {
                $WslSrc = "$BuilderWorkDir/closure-diff.nar.gz"
                $WslDst = ConvertTo-WslPath -WindowsPath $LocalClosureGz
                Invoke-Checked -FilePath "wsl" -Arguments @("-e", "cp", "-f", $WslSrc, $WslDst) -ErrorMessage "Failed to copy closure diff from WSL"
            }
            else {
                Copy-Item -LiteralPath "$BuilderWorkDir/closure-diff.nar.gz" -Destination $LocalClosureGz -Force
            }
        }
        else {
            [System.IO.File]::WriteAllBytes($LocalClosureGz, [byte[]]@())
        }

        $ProdDirCreated = $true
        $qProdTmpDir = ConvertTo-BashSingleQuoted $ProdTmpDir
        $qProdRepoPath = ConvertTo-BashSingleQuoted $ProdRepoPath
        $qMissingCount = ConvertTo-BashSingleQuoted $MissingCount
        $qPrevSystem = ConvertTo-BashSingleQuoted $PrevSystem
        $AutoRollbackFlag = if ($AutoRollback) { "1" } else { "0" }
        $qAutoRollbackFlag = ConvertTo-BashSingleQuoted $AutoRollbackFlag
        $qSkipLegacyFlag = ConvertTo-BashSingleQuoted $(if ($SkipLegacyDbCheck) { "1" } else { "0" })

        Invoke-Checked -FilePath "ssh" -Arguments ($ProdSshArgs + @($ProdTarget, "mkdir -p $qProdTmpDir && chmod 0700 $qProdTmpDir")) -ErrorMessage "Failed to create prod staging dir"
        Invoke-Checked -FilePath "scp" -Arguments ($ProdScpArgs + @($LocalBundle, "${ProdTarget}:$ProdTmpDir/repo.bundle")) -ErrorMessage "Failed to upload git bundle to prod"
        if ([int]$MissingCount -gt 0) {
            Invoke-Checked -FilePath "scp" -Arguments ($ProdScpArgs + @($LocalClosureGz, "${ProdTarget}:$ProdTmpDir/closure-diff.nar.gz")) -ErrorMessage "Failed to upload closure diff to prod"
        }

        $ApplyScript = @"
set -euo pipefail
PROD_TMP=$qProdTmpDir
PROD_REPO=$qProdRepoPath
TOPLEVEL=$qToplevelPath
MISSING_COUNT=$qMissingCount
SKIP_LEGACY_DB_CHECK=$qSkipLegacyFlag
AUTO_ROLLBACK=$qAutoRollbackFlag
PREV_SYSTEM=$qPrevSystem
SWITCH_ATTEMPTED=0
GIT_MERGED=0

if [[ ! "`$TOPLEVEL" =~ ^/nix/store/[A-Za-z0-9._+-]+`$ ]]; then
  echo "ERROR: Invalid TOPLEVEL path: `$TOPLEVEL" >&2
  exit 1
fi

mkdir -p /run/lock
exec 9>/run/lock/homestead-deploy.lock
if ! flock -n 9; then
  echo "ERROR: Another deployment is currently running on this host." >&2
  exit 1
fi

rollback_prod() {
  local rc="`${1:-1}"
  trap - INT TERM
  if [ "`$AUTO_ROLLBACK" != "1" ]; then
    exit "`$rc"
  fi
  echo "WARNING: Switch failed (exit `$rc); executing auto-rollback while holding deploy lock..." >&2
  if [ "`$SWITCH_ATTEMPTED" -eq 1 ] && [[ "`$PREV_SYSTEM" =~ ^/nix/store/[A-Za-z0-9._+-]+`$ ]]; then
    echo "Rolling back system profile to `$PREV_SYSTEM..." >&2
    nix-env -p /nix/var/nix/profiles/system --set "`$PREV_SYSTEM" || true
    "`$PREV_SYSTEM/bin/switch-to-configuration" switch || true
  fi
  if [ -r "`$PROD_TMP/prev_git_head" ] && [ -d "`$PROD_REPO/.git" ]; then
    local prev_head cur_head
    prev_head=`$(tr -d '[:space:]' < "`$PROD_TMP/prev_git_head" || true)
    if [[ "`$prev_head" =~ ^[0-9a-fA-F]{40}`$ ]]; then
      cur_head=`$(git -c "safe.directory=`$PROD_REPO" -C "`$PROD_REPO" rev-parse HEAD 2>/dev/null || true)
      if [ -n "`$cur_head" ] && [ "`$cur_head" != "`$prev_head" ]; then
        echo "Resetting `$PROD_REPO HEAD back to `$prev_head (reset --keep)..." >&2
        git -c "safe.directory=`$PROD_REPO" -C "`$PROD_REPO" reset --keep "`$prev_head" || true
      fi
    fi
  fi
  exit "`$rc"
}

on_interrupt() {
  local sig="`${1:-TERM}"
  local rc=143
  if [ "`$sig" = "INT" ]; then rc=130; fi
  trap - INT TERM
  if [ "`$AUTO_ROLLBACK" = "1" ] && { [ "`$SWITCH_ATTEMPTED" -eq 1 ] || [ "`$GIT_MERGED" -eq 1 ]; }; then
    rollback_prod "`$rc"
  fi
  exit "`$rc"
}
trap 'on_interrupt INT' INT
trap 'on_interrupt TERM' TERM

if [ "`$MISSING_COUNT" -gt 0 ]; then
  echo "Importing `$MISSING_COUNT Nix store path(s)..."
  gzip -dc "`$PROD_TMP/closure-diff.nar.gz" | nix-store --import >/dev/null
fi

if [ "`$SKIP_LEGACY_DB_CHECK" != "1" ]; then
  LEGACY_DB="/srv/storage/appdata/harbordesk/harbordesk.db"
  NEW_DB="/srv/storage/system/harbordesk/harbordesk.db"
  CFG_DATA_DIR=""
  if [ -r "`$TOPLEVEL/etc/systemd/system/harbordesk.service" ]; then
    CFG_DATA_DIR=`$(sed -nE 's/^Environment="HARBORDESK_DATA_DIR=([^"]*)".*/\1/p' "`$TOPLEVEL/etc/systemd/system/harbordesk.service" | head -n1 || true)
  fi
  if [ -z "`$CFG_DATA_DIR" ] || [ "`$CFG_DATA_DIR" = "/srv/storage/system/harbordesk" ]; then
    if [ -e "`$LEGACY_DB" ] && [ ! -e "`$NEW_DB" ]; then
      echo "ERROR: Found legacy HarborDesk DB at `$LEGACY_DB while `$NEW_DB does not exist." >&2
      echo "ERROR: Aborting switch to prevent starting HarborDesk with an empty database." >&2
      echo "ERROR: One-time migration command:" >&2
      echo "  sudo systemctl stop harbordesk harbordesk-syshelper && sudo install -d -m 0755 -o root -g root /srv/storage/system && sudo mv /srv/storage/appdata/harbordesk /srv/storage/system/harbordesk" >&2
      exit 2
    fi
  fi
fi

if [ -d "`$PROD_REPO/.git" ]; then
  DIRTY=`$(git -c "safe.directory=`$PROD_REPO" -C "`$PROD_REPO" status --porcelain -uno)
  if [ -n "`$DIRTY" ]; then
    echo "ERROR: Production repo `$PROD_REPO has uncommitted tracked changes:" >&2
    echo "`$DIRTY" >&2
    exit 1
  fi
  git -c "safe.directory=`$PROD_REPO" -C "`$PROD_REPO" rev-parse HEAD > "`$PROD_TMP/prev_git_head" || true
  echo "Fast-forwarding `$PROD_REPO from bundle..."
  git -c "safe.directory=`$PROD_REPO" -C "`$PROD_REPO" fetch "`$PROD_TMP/repo.bundle" HEAD
  git -c "safe.directory=`$PROD_REPO" -C "`$PROD_REPO" merge --ff-only FETCH_HEAD
  GIT_MERGED=1
fi

echo "Activating `$TOPLEVEL..."
SWITCH_ATTEMPTED=1
nix-env -p /nix/var/nix/profiles/system --set "`$TOPLEVEL" || rollback_prod `$?
"`$TOPLEVEL/bin/switch-to-configuration" switch || rollback_prod `$?
trap - INT TERM
"@
        [System.IO.File]::WriteAllText($LocalApplySh, (Normalize-LF $ApplyScript), $Utf8NoBom)
        Invoke-Checked -FilePath "scp" -Arguments ($ProdScpArgs + @($LocalApplySh, "${ProdTarget}:$ProdTmpDir/apply.sh")) -ErrorMessage "Failed to upload apply script to prod"

        $qApplySh = ConvertTo-BashSingleQuoted "$ProdTmpDir/apply.sh"
        if ($null -ne $SudoPassword) {
            Invoke-ProcessWithStdin -FilePath "ssh" -Arguments ($ProdSshArgs + @($ProdTarget, "sudo -S -p '' bash $qApplySh")) -StdinText ($SudoPassword + "`n") -ErrorMessage "Production apply failed"
        }
        else {
            Invoke-Checked -FilePath "ssh" -Arguments ($ProdSshArgs + @($ProdTarget, "sudo bash $qApplySh")) -ErrorMessage "Production apply failed"
        }

        Write-Step "7. Running HarborDesk healthchecks on production"
        $qCheckBin = ConvertTo-BashSingleQuoted "$ToplevelPath/sw/bin/harbordesk-check-release"
        $qHdUnit = ConvertTo-BashSingleQuoted "$ToplevelPath/etc/systemd/system/harbordesk.service"
        $qMissingErr = ConvertTo-BashSingleQuoted "ERROR: harbordesk-check-release not found or not executable at $ToplevelPath/sw/bin/harbordesk-check-release while harbordesk.service is present; failing healthcheck!"
        $qSkipInfo = ConvertTo-BashSingleQuoted "INFO: harbordesk.service not present in $ToplevelPath; skipping HarborDesk healthcheck."
        $checkRemoteCmd = "if [ -x $qCheckBin ]; then out=`$(mktemp); trap 'rm -f `"`$out`"' EXIT; if $qCheckBin >`"`$out`" 2>&1; then cat `"`$out`"; else rc=`$?; cat `"`$out`" >&2; if grep -qiE 'permission denied|operation not permitted' `"`$out`"; then exit 77; fi; exit `"`$rc`"; fi; elif [ -e $qHdUnit ]; then echo $qMissingErr >&2; exit 1; else echo $qSkipInfo; fi"
        try {
            & ssh @ProdSshArgs $ProdTarget $checkRemoteCmd
            $checkRc = $LASTEXITCODE
            if ($checkRc -eq 77) {
                Write-Info "Non-sudo healthcheck hit permission denied (ProdUser '$ProdUser' may differ from admin.name); retrying harbordesk-check-release via sudo..."
                if ($null -ne $SudoPassword) {
                    Invoke-ProcessWithStdin -FilePath "ssh" -Arguments ($ProdSshArgs + @($ProdTarget, "sudo -S -p '' $qCheckBin")) -StdinText ($SudoPassword + "`n") -ErrorMessage "Production healthchecks failed"
                }
                else {
                    Invoke-Checked -FilePath "ssh" -Arguments ($ProdSshArgs + @($ProdTarget, "sudo $qCheckBin")) -ErrorMessage "Production healthchecks failed"
                }
            }
            elseif ($checkRc -ne 0) {
                throw "Production healthchecks failed (exit code $checkRc)"
            }
        }
        catch {
            if ($AutoRollback -and $PrevSystem -match '^/nix/store/[A-Za-z0-9._+-]+$') {
                Write-WarnMsg "Healthchecks failed; rolling back production to $PrevSystem (and restoring Git HEAD if changed)..."
                $LocalRollbackSh = Join-Path $LocalTmpDir "rollback.sh"
                $RollbackScript = @"
set -euo pipefail
PROD_TMP=$qProdTmpDir
PROD_REPO=$qProdRepoPath
PREV_SYSTEM=$qPrevSystem

if [[ ! "`$PREV_SYSTEM" =~ ^/nix/store/[A-Za-z0-9._+-]+`$ ]]; then
  echo "ERROR: Invalid PREV_SYSTEM path: `$PREV_SYSTEM" >&2
  exit 1
fi

mkdir -p /run/lock
exec 9>/run/lock/homestead-deploy.lock
if ! flock -w 30 9; then
  echo "ERROR: Could not acquire deploy lock for rollback." >&2
  exit 1
fi

echo "Rolling back system profile to `$PREV_SYSTEM..."
nix-env -p /nix/var/nix/profiles/system --set "`$PREV_SYSTEM"
"`$PREV_SYSTEM/bin/switch-to-configuration" switch

if [ -r "`$PROD_TMP/prev_git_head" ] && [ -d "`$PROD_REPO/.git" ]; then
  PREV_HEAD=`$(tr -d '[:space:]' < "`$PROD_TMP/prev_git_head" || true)
  if [[ "`$PREV_HEAD" =~ ^[0-9a-fA-F]{40}`$ ]]; then
    CUR_HEAD=`$(git -c "safe.directory=`$PROD_REPO" -C "`$PROD_REPO" rev-parse HEAD 2>/dev/null || true)
    if [ -n "`$CUR_HEAD" ] && [ "`$CUR_HEAD" != "`$PREV_HEAD" ]; then
      echo "Resetting `$PROD_REPO HEAD back to `$PREV_HEAD (reset --keep)..."
      git -c "safe.directory=`$PROD_REPO" -C "`$PROD_REPO" reset --keep "`$PREV_HEAD"
    fi
  fi
fi
"@
                [System.IO.File]::WriteAllText($LocalRollbackSh, (Normalize-LF $RollbackScript), $Utf8NoBom)
                Invoke-Checked -FilePath "scp" -Arguments ($ProdScpArgs + @($LocalRollbackSh, "${ProdTarget}:$ProdTmpDir/rollback.sh")) -ErrorMessage "Failed to upload rollback script to prod"
                $qRollbackSh = ConvertTo-BashSingleQuoted "$ProdTmpDir/rollback.sh"
                if ($null -ne $SudoPassword) {
                    Invoke-ProcessWithStdin -FilePath "ssh" -Arguments ($ProdSshArgs + @($ProdTarget, "sudo -S -p '' bash $qRollbackSh")) -StdinText ($SudoPassword + "`n") -ErrorMessage "Auto-rollback failed"
                }
                else {
                    Invoke-Checked -FilePath "ssh" -Arguments ($ProdSshArgs + @($ProdTarget, "sudo bash $qRollbackSh")) -ErrorMessage "Auto-rollback failed"
                }
            }
            throw
        }
    }

    Write-Host ""
    Write-Host "Deployment completed successfully ($ShortCommit, builder=$BuilderMode)." -ForegroundColor Green
}
finally {
    $SudoPassword = $null
    if ($BuilderDirCreated) {
        try {
            if ($BuilderMode -eq "vmware") {
                & ssh @VmSshArgs $VmTarget "rm -rf $(ConvertTo-BashSingleQuoted $BuilderWorkDir)" 2>$null | Out-Null
            }
            elseif ($BuilderMode -eq "wsl-nix") {
                & wsl -e rm -rf $BuilderWorkDir 2>$null | Out-Null
            }
            elseif ($BuilderMode -eq "local-nix") {
                if (Test-Path -LiteralPath $BuilderWorkDir) {
                    Remove-Item -LiteralPath $BuilderWorkDir -Recurse -Force -ErrorAction SilentlyContinue
                }
                $winFallbackDir = Join-Path ([System.IO.Path]::GetTempPath()) (Split-Path -Leaf $BuilderWorkDir)
                if ($winFallbackDir -ne $BuilderWorkDir -and (Test-Path -LiteralPath $winFallbackDir)) {
                    Remove-Item -LiteralPath $winFallbackDir -Recurse -Force -ErrorAction SilentlyContinue
                }
            }
        }
        catch {
            Write-WarnMsg "Best-effort builder cleanup failed for $BuilderWorkDir"
        }
    }
    if ($ProdDirCreated) {
        try {
            & ssh @ProdSshArgs $ProdTarget "rm -rf $(ConvertTo-BashSingleQuoted $ProdTmpDir)" 2>$null | Out-Null
        }
        catch {
            Write-WarnMsg "Best-effort production cleanup failed for $ProdTmpDir"
        }
    }
    if (Test-Path -LiteralPath $LocalTmpDir) {
        Remove-Item -LiteralPath $LocalTmpDir -Recurse -Force -ErrorAction SilentlyContinue
    }
}
