{
  description = "Gymbag — Single-binary HTTPS Reverse Proxy & Proof-of-Work WAF";

  inputs = {
    nixpkgs.url = "github:NixOS/nixpkgs/nixos-unstable";
  };

  outputs = { self, nixpkgs }:
    let
      supportedSystems = [
        "x86_64-linux"
        "aarch64-linux"
        "x86_64-darwin"
        "aarch64-darwin"
      ];
      forAllSystems = nixpkgs.lib.genAttrs supportedSystems;
      version =
        if self ? shortRev then "0.2.0-${self.shortRev}"
        else "0.2.0-dirty";
    in
    {
      overlays = {
        default = final: _prev: {
          gymbag = final.callPackage ./nix/package.nix {
            inherit version;
            src = self;
          };
        };
        gymbag = self.overlays.default;
      };

      packages = forAllSystems (system:
        let
          pkgs = nixpkgs.legacyPackages.${system};
          gymbag = pkgs.callPackage ./nix/package.nix {
            inherit version;
            src = self;
          };
          ociImage = pkgs.dockerTools.buildLayeredImage {
            name = "ghcr.io/evil-project/gymbag";
            tag = version;
            contents = [
              gymbag
              pkgs.cacert
            ];
            fakeRootCommands = ''
              mkdir -p ./etc ./app/certs ./tmp
              chmod 1777 ./tmp
              cat > ./etc/passwd <<'EOF'
              root:x:0:0:root:/root:/bin/sh
              gymbag:x:10001:10001:gymbag:/app:/sbin/nologin
              EOF
              cat > ./etc/group <<'EOF'
              root:x:0:
              gymbag:x:10001:
              EOF
              cp ${self}/Gymbagfile ./app/Gymbagfile
              chown -R 10001:10001 ./app
            '';
            config = {
              User = "10001:10001";
              WorkingDir = "/app";
              Entrypoint = [ "${gymbag}/bin/gymbag" ];
              Cmd = [ "run" "--config" "/app/Gymbagfile" ];
              Env = [
                "GYMBAG_BIND=0.0.0.0"
                "GYMBAG_CONFIG=/app/Gymbagfile"
                "GYMBAG_CERT_DIR=/app/certs"
                "GYMBAG_AUTO_HOSTS=off"
                "SSL_CERT_FILE=${pkgs.cacert}/etc/ssl/certs/ca-bundle.crt"
              ];
              ExposedPorts = {
                "80/tcp" = { };
                "443/tcp" = { };
                "8443/tcp" = { };
              };
              Volumes = {
                "/app/certs" = { };
              };
              Labels = {
                "org.opencontainers.image.title" = "Gymbag";
                "org.opencontainers.image.description" = "Single-binary HTTP/HTTPS, SSH & Minecraft Proof-of-Work Gateway in pure Go";
                "org.opencontainers.image.source" = "https://github.com/Evil-Project/gymbag";
                "org.opencontainers.image.licenses" = "Apache-2.0";
                "org.opencontainers.image.version" = version;
              };
            };
          };
        in
        {
          default = gymbag;
          inherit gymbag;
        }
        // pkgs.lib.optionalAttrs pkgs.stdenv.isLinux {
          inherit ociImage;
          dockerImage = ociImage;
        });

      apps = forAllSystems (system: {
        default = {
          type = "app";
          program = "${self.packages.${system}.default}/bin/gymbag";
        };
      });

      devShells = forAllSystems (system:
        let
          pkgs = nixpkgs.legacyPackages.${system};
        in
        {
          default = pkgs.mkShell {
            packages = with pkgs; [
              (pkgs.go_1_27 or pkgs.go)
              gopls
              git
            ];
          };
        });

      nixosModules = {
        gymbag = { pkgs, lib, ... }: {
          imports = [ ./nix/module.nix ];
          services.gymbag.package = lib.mkOptionDefault self.packages.${pkgs.stdenv.hostPlatform.system}.gymbag;
        };
        default = self.nixosModules.gymbag;
      };

      checks = forAllSystems (system:
        let
          pkgs = nixpkgs.legacyPackages.${system};
        in
        {
          gymbag = self.packages.${system}.gymbag;
        }
        // pkgs.lib.optionalAttrs pkgs.stdenv.isLinux {
          nixos-module-eval =
            let
              eval = nixpkgs.lib.nixosSystem {
                inherit system;
                modules = [
                  self.nixosModules.default
                  {
                    fileSystems."/" = {
                      device = "none";
                      fsType = "tmpfs";
                    };
                    boot.loader.grub.enable = false;
                    system.stateVersion = "24.11";
                    services.gymbag = {
                      enable = true;
                      openFirewall = true;
                      sshPort = 22;
                      minecraftPort = 25565;
                      verifyPort = 8443;
                      checkConfig = true;
                      settings = {
                        sites = [
                          {
                            domain = "app.example.com";
                            upstreams = [ "http://127.0.0.1:3000" ];
                            waf.verify_level = 3;
                          }
                        ];
                      };
                    };
                  }
                ];
              };
              ports = eval.config.networking.firewall.allowedTCPPorts;
              svc = eval.config.systemd.services.gymbag;
            in
            assert builtins.elem 80 ports;
            assert builtins.elem 443 ports;
            assert builtins.elem 22 ports;
            assert builtins.elem 25565 ports;
            assert builtins.elem 8443 ports;
            assert svc.environment.GYMBAG_CERT_DIR == "/var/lib/gymbag/certs";
            assert svc.environment.GYMBAG_AUTO_HOSTS == "off";
            assert svc.serviceConfig.DynamicUser == true;
            pkgs.writeText "gymbag-nixos-module-eval" ''
              execStart=${svc.serviceConfig.ExecStart}
              ports=${nixpkgs.lib.concatMapStringsSep "," toString ports}
            '';
        });
    };
}
