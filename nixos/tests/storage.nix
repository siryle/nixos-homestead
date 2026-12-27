{ pkgs }:

pkgs.testers.runNixOSTest {
  name = "homelab-storage-dependencies";

  nodes.machine = { pkgs, ... }: {
    imports = [
      ../modules/options.nix
      ../modules/storage.nix
    ];
    _module.args.host.storage = {
      enable = true;
      # Uppercase hex verifies storage.nix normalizes UUIDs to lowercase.
      uuid = "11111111-2222-4333-8444-55555555555A";
      fsType = "ext4";
      mountPoint = "/srv/storage";
    };

    # This disposable VM disk is the only disk the test formats.
    virtualisation.emptyDiskImages = [ 128 ];
    environment.systemPackages = [ pkgs.e2fsprogs ];

    systemd.services.storage-writer = {
      requires = [ "homelab-storage-ready.service" ];
      after = [ "homelab-storage-ready.service" ];
      bindsTo = [ "homelab-storage-ready.service" ];
      serviceConfig = {
        Type = "oneshot";
        RemainAfterExit = true;
      };
      script = "echo test-data > /srv/storage/probe";
    };
  };

  testScript = ''
    machine.start()
    machine.wait_for_unit("multi-user.target")

    with subtest("missing disk blocks writers but leaves the machine bootable"):
        machine.fail("systemctl start storage-writer.service")
        machine.fail("test -e /srv/storage/probe")

    with subtest("a filesystem with the wrong UUID cannot satisfy the guard"):
        machine.succeed("mkfs.ext4 -F -U aaaaaaaa-bbbb-4ccc-8ddd-eeeeeeeeeeee /dev/vdb")
        machine.succeed("mkdir -p /srv/storage && mount /dev/vdb /srv/storage")
        machine.wait_until_succeeds("systemctl is-active --quiet srv-storage.mount")
        machine.succeed("systemctl reset-failed")
        machine.fail("systemctl start storage-writer.service")
        machine.fail("test -e /srv/storage/probe")
        machine.succeed("systemctl stop srv-storage.mount")

    with subtest("a matching data filesystem permits writes"):
        machine.succeed("mkfs.ext4 -F -U 11111111-2222-4333-8444-55555555555a /dev/vdb")
        machine.succeed("udevadm settle")
        machine.wait_until_succeeds("test -e /dev/disk/by-uuid/11111111-2222-4333-8444-55555555555a")
        machine.succeed("systemctl reset-failed")
        machine.succeed("systemctl start storage-writer.service")
        machine.succeed("grep -qx test-data /srv/storage/probe")

    with subtest("unmounting the data filesystem stops dependent writers"):
        machine.succeed("systemctl stop srv-storage.mount")
        machine.wait_until_fails("systemctl is-active --quiet storage-writer.service")
        machine.wait_until_fails("systemctl is-active --quiet homelab-storage-ready.service")
        machine.fail("test -e /srv/storage/probe")
  '';
}
