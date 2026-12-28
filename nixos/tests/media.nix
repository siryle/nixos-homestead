{ pkgs, testBins }:
pkgs.testers.runNixOSTest {
  name = "harbordesk-usb";
  nodes.machine = { pkgs, ... }: {
    virtualisation.memorySize = 2048;
    virtualisation.diskSize = 4096;
    environment.systemPackages = with pkgs; [
      util-linux e2fsprogs gptfdisk ntfs3g exfatprogs dosfstools psmisc kmod mergerfs
    ];
    systemd.tmpfiles.rules = [ "d /mnt 0755 root root -" ];
    # Keep the guest isolated from real disks and external SMB services.
    environment.etc."samba/smb.conf".text = "[global]\n";
  };
  testScript = ''
    machine.start()
    machine.wait_for_unit("multi-user.target")
    machine.succeed("bash ${./media-vm.sh} ${testBins}/bin")
  '';
}
