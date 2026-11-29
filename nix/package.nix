{ lib
, buildGoModule
, buildGo127Module ? null
, version ? "0.2.0"
, src ? ../.
}:

let
  goBuilder = if buildGo127Module != null then buildGo127Module else buildGoModule;
  cleanSrc = lib.cleanSourceWith {
    inherit src;
    filter = path: type:
      let
        relPath = lib.removePrefix (toString src + "/") (toString path);
      in
      relPath == "go.mod"
      || relPath == "cmd"
      || lib.hasPrefix "cmd/" relPath
      || relPath == "internal"
      || lib.hasPrefix "internal/" relPath;
  };
in
goBuilder {
  pname = "gymbag";
  inherit version;
  src = cleanSrc;
  vendorHash = null;
  subPackages = [ "cmd/gymbag" ];
  ldflags = [
    "-s"
    "-w"
    "-X gymbag/internal/cli.Version=${version}"
  ];
  env.CGO_ENABLED = "0";
  doCheck = true;

  meta = {
    description = "Single-binary HTTPS reverse proxy & Proof-of-Work WAF in pure Go";
    homepage = "https://github.com/Evil-Project/gymbag";
    license = lib.licenses.asl20;
    mainProgram = "gymbag";
    platforms = lib.platforms.unix;
  };
}
