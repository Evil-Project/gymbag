#!/usr/bin/env bash
set -euo pipefail

RUNTIME="auto"
TARGET="linux"
TAG="gymbag:local"
VERSION="0.2.0"
PLATFORM=""
OCI_OUT=""
PUSH="false"

usage() {
  cat <<'EOF'
Build Gymbag OCI images for Linux (Docker, Podman, Apple container) or FreeBSD (Daemonless.io).

Usage:
  packaging/container/build-images.sh [options]

Options:
  --runtime <auto|container|podman|docker>  Container CLI to use (default: auto)
  --target <linux|daemonless|all>           Target image flavor (default: linux)
  --tag <image:tag>                         Image tag (default: gymbag:local)
  --version <ver>                           Version stamped into binary/labels (default: 0.2.0)
  --platform <os/arch[,os/arch]>            Target platform(s)
  --oci-out <path>                          Export an OCI archive tarball (.tar)
  --push                                    Push built image(s) to registry
  -h, --help                                Show this help
EOF
}

while [[ $# -gt 0 ]]; do
  case "$1" in
    --runtime)
      RUNTIME="${2:?missing value for --runtime}"
      shift 2
      ;;
    --target)
      TARGET="${2:?missing value for --target}"
      shift 2
      ;;
    --tag)
      TAG="${2:?missing value for --tag}"
      shift 2
      ;;
    --version)
      VERSION="${2:?missing value for --version}"
      shift 2
      ;;
    --platform)
      PLATFORM="${2:?missing value for --platform}"
      shift 2
      ;;
    --oci-out)
      OCI_OUT="${2:?missing value for --oci-out}"
      shift 2
      ;;
    --push)
      PUSH="true"
      shift
      ;;
    -h|--help)
      usage
      exit 0
      ;;
    *)
      echo "Unknown option: $1" >&2
      usage >&2
      exit 2
      ;;
  esac
done

case "${TARGET}" in
  linux|daemonless|all) ;;
  *)
    echo "Unsupported --target: ${TARGET} (expected linux, daemonless, or all)" >&2
    exit 2
    ;;
esac

if [[ "${TARGET}" == "all" && -n "${OCI_OUT}" ]]; then
  echo "--oci-out cannot be combined with --target all; build linux and daemonless separately" >&2
  exit 2
fi

if [[ "${RUNTIME}" == "auto" ]]; then
  if [[ "$(uname -s)" == "Darwin" ]]; then
    if command -v container >/dev/null 2>&1; then
      RUNTIME="container"
    elif command -v podman >/dev/null 2>&1; then
      RUNTIME="podman"
    elif command -v docker >/dev/null 2>&1; then
      RUNTIME="docker"
    else
      echo "No supported container runtime found (container, podman, or docker)" >&2
      exit 1
    fi
  else
    if command -v podman >/dev/null 2>&1; then
      RUNTIME="podman"
    elif command -v docker >/dev/null 2>&1; then
      RUNTIME="docker"
    else
      echo "No supported container runtime found (podman or docker)" >&2
      exit 1
    fi
  fi
fi

case "${RUNTIME}" in
  container|podman|docker)
    if ! command -v "${RUNTIME}" >/dev/null 2>&1; then
      echo "Requested runtime '${RUNTIME}' is not installed" >&2
      exit 1
    fi
    ;;
  *)
    echo "Unsupported --runtime: ${RUNTIME} (expected auto, container, podman, or docker)" >&2
    exit 2
    ;;
esac

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_ROOT="$(cd "${SCRIPT_DIR}/../.." && pwd)"
cd "${REPO_ROOT}"

build_one() {
  local target_kind="$1"
  local containerfile="$2"
  local image_tag="$3"
  local platform="$4"
  local oci_out="$5"

  if [[ -z "${platform}" ]]; then
    if [[ "${target_kind}" == "daemonless" ]]; then
      platform="freebsd/amd64"
    elif [[ "${RUNTIME}" == "container" ]]; then
      if [[ "$(uname -m)" == "arm64" || "$(uname -m)" == "aarch64" ]]; then
        platform="linux/arm64"
      else
        platform="linux/amd64"
      fi
    fi
  fi

  case "${RUNTIME}" in
    container)
      if [[ "${target_kind}" == "daemonless" ]]; then
        echo "Warning: Apple 'container' runs Linux VMs; building FreeBSD OCI image '${image_tag}' for export/push." >&2
      fi
      local args=(build --file "${containerfile}" --build-arg "VERSION=${VERSION}" -t "${image_tag}")
      if [[ -n "${platform}" ]]; then
        args+=(--platform "${platform}")
      fi
      container "${args[@]}" .
      if [[ -n "${oci_out}" ]]; then
        mkdir -p "$(dirname "${oci_out}")"
        container image save -o "${oci_out}" "${image_tag}"
      fi
      if [[ "${PUSH}" == "true" ]]; then
        container image push "${image_tag}"
      fi
      ;;

    podman)
      local args=(build --format oci -f "${containerfile}" --build-arg "VERSION=${VERSION}" -t "${image_tag}")
      if [[ -n "${platform}" ]]; then
        args+=(--platform "${platform}")
      fi
      podman "${args[@]}" .
      if [[ -n "${oci_out}" ]]; then
        mkdir -p "$(dirname "${oci_out}")"
        podman save --format oci-archive -o "${oci_out}" "${image_tag}"
      fi
      if [[ "${PUSH}" == "true" ]]; then
        podman push "${image_tag}"
      fi
      ;;

    docker)
      local args=(buildx build -f "${containerfile}" --build-arg "VERSION=${VERSION}" -t "${image_tag}")
      if [[ -n "${platform}" ]]; then
        args+=(--platform "${platform}")
      fi
      if [[ -n "${oci_out}" ]]; then
        mkdir -p "$(dirname "${oci_out}")"
        args+=(--provenance=false --output "type=oci,dest=${oci_out}")
      elif [[ "${PUSH}" == "true" ]]; then
        args+=(--provenance=false --output "type=registry,oci-mediatypes=true")
      elif [[ "${target_kind}" == "daemonless" ]]; then
        echo "Docker daemon cannot load FreeBSD images locally; specify --oci-out <path.tar> or --push." >&2
        exit 2
      else
        args+=(--load)
      fi
      docker "${args[@]}" .
      ;;
  esac
}

if [[ "${TARGET}" == "linux" ]]; then
  build_one "linux" "Containerfile" "${TAG}" "${PLATFORM}" "${OCI_OUT}"
elif [[ "${TARGET}" == "daemonless" ]]; then
  build_one "daemonless" "packaging/daemonless/Containerfile" "${TAG}" "${PLATFORM}" "${OCI_OUT}"
else
  build_one "linux" "Containerfile" "${TAG}" "${PLATFORM}" ""
  build_one "daemonless" "packaging/daemonless/Containerfile" "${TAG}-freebsd" "${PLATFORM}" ""
fi
