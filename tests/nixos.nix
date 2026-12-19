{ pkgs, self }:
let
  receiver = { config, pkgs, ... }: {
    environment.etc."mk-preview".source = config.system.build.magickumaPreview;
    imports = [ self.nixosModules.server ];
    services.uptime-kuma.enable = true;
    virtualisation.memorySize = 2560;
    environment.systemPackages = [
      (pkgs.writeShellScriptBin "kuma-fixture" ''
        export NODE_PATH=${pkgs.uptime-kuma}/lib/node_modules/uptime-kuma/node_modules
        exec ${pkgs.nodejs}/bin/node ${./kuma-vm.cjs} "$@"
      '')
    ];
    services.magickuma.server = {
      reconciler = {
        enable = true;
        environmentFile = "/run/mk-test/reader.env";
      };
      enable = true;
      clients.peer = {
        tokenHashFiles = [ "/run/mk-test/peer" ];
        allowedMonitorTypes = [ "http" ];
        allowedNetworks = [ "127.0.0.1/32" ];
        allowedPorts = [ 8085 ];
      };
      clients.web = {
        tokenHashFiles = [
          "/run/mk-test/hash"
          "/run/mk-test/second"
        ];
        allowedMonitorTypes = [ "http" ];
        allowedNetworks = [ "127.0.0.1/32" ];
        allowedPorts = [ 8085 ];
      };
    };
    networking.firewall.allowedTCPPorts = [ 443 ];
    services.nginx.enable = true;
    services.nginx.virtualHosts.server = {
      onlySSL = true;
      sslCertificate = "/run/mk-test/cert.pem";
      sslCertificateKey = "/run/mk-test/key.pem";
      locations."/api/v1/".proxyPass = "http://127.0.0.1:8085";
    };
    systemd.services.magickuma-fixture = {
      wantedBy = [ "multi-user.target" ];
      before = [
        "nginx.service"
        "magickuma-server.service"
        "nginx-config-reload.service"
      ];
      serviceConfig = {
        Type = "oneshot";
        RemainAfterExit = true;
      };
      script = ''
        install -d -m 0750 -g nginx /run/mk-test
        umask 077
        printf '%s' 'vm-peer-token' | ${pkgs.coreutils}/bin/sha256sum | cut -d' ' -f1 > /run/mk-test/peer
        printf '%s' 'vm-only-test-token' | ${pkgs.coreutils}/bin/sha256sum | cut -d' ' -f1 > /run/mk-test/hash
        printf '%s' 'vm-rotated-token' | ${pkgs.coreutils}/bin/sha256sum | cut -d' ' -f1 > /run/mk-test/second
        ${pkgs.openssl}/bin/openssl rand -hex 32 > /run/mk-test/password
        {
          echo AUTOKUMA__KUMA__URL=http://127.0.0.1:3001
          echo AUTOKUMA__KUMA__USERNAME=operator
          echo "AUTOKUMA__KUMA__PASSWORD=$(cat /run/mk-test/password)"
          echo AUTOKUMA__SYNC_INTERVAL=1
        } > /run/mk-test/reader.env
        ${pkgs.openssl}/bin/openssl req -x509 -newkey rsa:2048 -nodes -days 1 \
          -subj /CN=server -addext subjectAltName=DNS:server \
          -keyout /run/mk-test/key.pem -out /run/mk-test/cert.pem
        chgrp nginx /run/mk-test/{cert,key}.pem
        chmod 0640 /run/mk-test/{cert,key}.pem
      '';
    };
  };
in
pkgs.testers.runNixOSTest {
  name = "magickuma-publication";
  nodes.server = receiver;
  nodes.restored = receiver;
  nodes.peer = {
    imports = [ self.nixosModules.client ];
    services.magickuma.client = {
      enable = true;
      url = "https://server";
      tokenFile = "/run/peer.token";
      retryDelay = "2s";
    };
    monitoring.magickuma.monitors.health = {
      type = "http";
      name = "Peer";
      url = "http://127.0.0.1:8085/readyz";
    };
    systemd.services.magickuma-publish.environment.SSL_CERT_FILE = "/run/test-ca.pem";
  };
  nodes.client = { pkgs, lib, ... }: {
    imports = [ self.nixosModules.client ];
    services.nginx.enable = true;
    services.nginx.virtualHosts.localhost.locations."/".return = "200 ok";
    services.magickuma.client = {
      enable = true;
      url = "https://server";
      tokenFile = "/run/web.token";
      triggerServices = [ "nginx.service" ];
      interval = "4s";
      jitter = "0";
      retryDelay = "2s";
    };
    monitoring.magickuma.monitors.health = {
      type = "http";
      name = "Original";
      url = "http://127.0.0.1:8085/healthz";
    };
    systemd.services.magickuma-publish.environment.SSL_CERT_FILE = "/run/test-ca.pem";
    systemd.timers.magickuma-publish.timerConfig.AccuracySec = "1s";
    specialisation.changed.configuration.monitoring.magickuma.monitors.health.name =
      lib.mkForce "Changed";
    virtualisation.memorySize = 1536;
  };
  testScript = ''
    import base64
    import shlex
    server.start()
    server.wait_for_unit("multi-user.target")
    server.fail("test -e /var/lib/magickuma/magickuma-state-v1")
    server.wait_for_open_port(3001)
    server.wait_until_succeeds("curl -fsS http://127.0.0.1:3001/ >/dev/null")
    server.succeed("kuma-fixture setup")
    server.succeed("systemctl start magickuma-init.service")
    server.succeed("systemctl start magickuma-server.service")
    server.wait_for_unit("magickuma-server.service")
    server.succeed("systemctl start magickuma-validate.service")
    server.succeed("/etc/mk-preview | grep '0 new retirements'")
    server.wait_for_unit("nginx.service")
    server.succeed("systemctl start magickuma-reader.service")
    server.wait_for_unit("magickuma-reader.service")
    server.wait_until_succeeds("magickuma status --all | grep STALE")
    # Allocate a real pseudo-terminal. Plain pipes and JSON must stay clean.
    def terminal(command):
        return server.succeed(f"env -u NO_COLOR TERM=xterm ${pkgs.util-linux}/bin/script -q -c {shlex.quote(command)} /dev/null")
    assert "\x1b[33mSTALE\x1b[0m" in terminal("magickuma status --all")
    assert "\x1b[31mFAIL\x1b[0m" in terminal("magickuma doctor")
    assert "\x1b[" not in terminal("NO_COLOR=1 magickuma status --all")
    assert "\x1b[" not in terminal("TERM=dumb magickuma status --all")
    assert "\x1b[" not in terminal("magickuma doctor --json")
    assert "\x1b[" not in terminal("magickuma status --all --json")
    assert "\x1b[" not in terminal("magickuma status --all | cat")
    server.fail("runuser -u nobody -- magickuma status --all")
    peer.start()
    client.start()
    client.wait_for_unit("multi-user.target")
    cert = base64.b64encode(server.succeed("cat /run/mk-test/cert.pem").encode()).decode()
    client.succeed(f"echo {cert} | base64 -d > /run/test-ca.pem; printf vm-only-test-token > /run/web.token")
    peer.wait_for_unit("multi-user.target")
    peer.succeed(f"echo {cert} | base64 -d > /run/test-ca.pem; printf vm-peer-token > /run/peer.token")
    server.wait_until_succeeds("grep -q Peer /var/lib/magickuma/manifests/peer.json")
    record = "/var/lib/magickuma/manifests/web.json"
    stamp = "/var/lib/magickuma/metadata/web.json"
    # Boot activation queued the oneshot, whose retries now see the credentials.
    server.wait_until_succeeds(f"test -s {record}")
    server.wait_until_succeeds(f"test -s {stamp}")
    client.succeed("systemctl stop magickuma-publish.timer")
    server.wait_until_succeeds("kuma-fixture Original")
    original_history = server.succeed("kuma-fixture Original").strip()
    server.succeed("magickuma status --client web | grep OK")
    export = "/var/lib/magickuma-export/snapshot.json"
    server.wait_until_succeeds("magickuma doctor --verbose")
    server.succeed("curl -fsS http://127.0.0.1:8085/metrics | grep -x 'magickuma_reader_current 1'")
    assert "\x1b[32mOK\x1b[0m" in terminal("magickuma doctor")
    server.succeed(f"rm {export}")
    server.wait_until_succeeds(f"grep -q Original {export}")
    server.succeed("systemctl kill --kill-whom=main --signal=KILL magickuma-reader.service")
    server.wait_until_succeeds("systemctl is-active magickuma-reader.service")

    def next_stamp(command):
        old = server.succeed(f"cat {stamp}").strip()
        client.succeed(command)
        server.wait_until_succeeds(f"test \"$(cat {stamp})\" != {shlex.quote(old)}")
    next_stamp("printf vm-rotated-token > /run/web.token && systemctl start magickuma-publish")
    server.succeed("printf revoked | sha256sum | cut -d' ' -f1 > /run/mk-test/hash")
    server.succeed("systemctl restart magickuma-server")
    server.wait_until_succeeds("curl -fsS http://127.0.0.1:8085/readyz")
    client.succeed("printf vm-only-test-token > /run/web.token")
    client.fail("systemctl start magickuma-publish")
    client.succeed("systemctl show -p ExecMainStatus --value magickuma-publish | grep -x 3")
    client.succeed("sleep 3; systemctl is-failed magickuma-publish")
    next_stamp("printf vm-rotated-token > /run/web.token && systemctl start magickuma-publish")
    next_stamp("systemctl restart nginx")
    client.succeed("systemctl stop nginx")
    next_stamp("systemctl start nginx")
    server.succeed("systemctl stop magickuma-reader")
    server.fail("magickuma doctor --json")
    client.succeed("/run/current-system/specialisation/changed/bin/switch-to-configuration test")
    server.wait_until_succeeds(f"grep -q Changed {record}")
    server.succeed("systemctl restart uptime-kuma")
    server.wait_until_succeeds("kuma-fixture Original")
    server.succeed("systemctl start magickuma-reader")
    server.wait_until_succeeds("magickuma doctor --verbose")
    server.wait_until_succeeds("kuma-fixture Changed")
    assert original_history == server.succeed("kuma-fixture Changed").strip()
    server.succeed("systemctl stop magickuma-server")
    client.succeed("systemctl restart nginx; systemctl is-active nginx; curl -fsS http://localhost/ >/dev/null")
    server.succeed("systemctl start magickuma-server")
    peer.shutdown()
    client.shutdown()
    server.succeed("systemctl restart magickuma-server")
    server.wait_until_succeeds(f"grep -q Changed {export}")
    server.succeed("systemctl stop magickuma-server")
    # A single missing client must not be mistaken for an empty publication.
    server.succeed(f"mv {record} /var/lib/saved-web.json")
    server.fail("systemctl start magickuma-validate.service")
    server.succeed(f"grep -q Changed {export}")
    server.succeed(f"mv /var/lib/saved-web.json {record}")
    server.succeed("systemctl start magickuma-validate.service")
    server.succeed("mv /var/lib/magickuma /var/lib/saved-state")
    server.succeed("systemctl start magickuma-server")
    server.fail("systemctl is-active magickuma-server")
    server.succeed(f"grep -q Changed {export}")
    server.succeed("mv /var/lib/saved-state /var/lib/magickuma")
    server.succeed("systemctl start magickuma-server")
    server.wait_until_succeeds("magickuma status --all | grep OK")
    # Restrict a disposable export mount, leaving authoritative state intact.
    server.succeed("systemctl stop magickuma-reader magickuma-server")
    server.succeed("mount -t tmpfs -o size=1m tmpfs /var/lib/magickuma-export && chown magickuma:magickuma /var/lib/magickuma-export")
    server.succeed("systemctl start magickuma-server")
    server.wait_until_succeeds(f"grep -q Changed {export}")
    server.succeed(f"(dd if=/dev/zero of={export}.fill bs=1M count=2 || true) && mv {export} {export}.saved")
    server.wait_until_succeeds("curl -fsS http://127.0.0.1:8085/metrics | grep -E '^magickuma_generation_failures_total [1-9]'")
    server.fail("magickuma doctor")
    server.succeed(f"rm {export}.fill")
    server.wait_until_succeeds(f"cmp {export} {export}.saved")
    server.succeed("systemctl stop magickuma-server uptime-kuma")
    # The test driver shares /tmp/shared between guests. Include the test
    # credentials so the replacement reader can log into the restored Kuma.
    server.succeed("tar -C / -cf /tmp/shared/cold.tar var/lib/magickuma var/lib/magickuma-autokuma var/lib/private/uptime-kuma run/mk-test")
    server.shutdown()
    restored.start()
    restored.wait_for_unit("multi-user.target")
    restored.succeed("systemctl stop uptime-kuma nginx")
    restored.succeed("mv /var/lib/private/uptime-kuma /var/lib/unused-kuma && tar -C / -xf /tmp/shared/cold.tar && rm /tmp/shared/cold.tar")
    restored.succeed("systemctl start uptime-kuma nginx magickuma-server magickuma-reader")
    restored.wait_until_succeeds("magickuma doctor --verbose")
    restored.wait_until_succeeds("kuma-fixture Changed")
    restored.succeed(f"grep -q 'peer.health' {export} && grep -q 'web.health' {export}")
    assert original_history == restored.succeed("kuma-fixture Changed").strip()
  '';
}
