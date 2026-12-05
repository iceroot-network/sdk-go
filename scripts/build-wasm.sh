#!/usr/bin/env bash
# Builds the embedded module from sdk-rust (beside this repository, or SDK_RUST_DIR) with fixed
# release settings. The same sdk-rust revision, Rust toolchain and clang give the same bytes.
set -euo pipefail
root=$(cd "$(dirname "$0")/.." && pwd)
rust=$(cd "${SDK_RUST_DIR:-$root/../sdk-rust}" && pwd)
export CC_wasm32_wasip1=${CC_wasm32_wasip1:-clang}
export AR_wasm32_wasip1=${AR_wasm32_wasip1:-llvm-ar}
export CARGO_TARGET_DIR=${CARGO_TARGET_DIR:-"$root/.build/cargo-target"}
revision=$(git -C "$rust" rev-parse HEAD)
# Build from the committed SDK and apply this host's transaction dispatch in a scratch tree.
# The input checkout and its Cargo files stay read-only.
mkdir -p "$root/.build"
source_dir=$(mktemp -d "$root/.build/sdk-rust.XXXXXX")
trap 'rm -rf -- "$source_dir"' EXIT
git -C "$rust" archive "$revision" | tar -x -C "$source_dir"
patch --batch --forward -d "$source_dir" -p1 < "$root/internal/wasm/transactions.patch"
cp "$root/internal/wasm/id_transactions.rs" "$source_dir/crates/iceroot-sdk-ffi/src/"
# Select the Rust repository's pinned toolchain even when invoked from Go.
cd "$source_dir"
export CARGO_PROFILE_RELEASE_OPT_LEVEL=z
export CARGO_PROFILE_RELEASE_LTO=true
export CARGO_PROFILE_RELEASE_CODEGEN_UNITS=1
export CARGO_PROFILE_RELEASE_STRIP=symbols
# Remove build-machine paths from the distributed module.
export RUSTFLAGS="${RUSTFLAGS:-} --remap-path-prefix=$source_dir=/sdk-rust --remap-path-prefix=${CARGO_HOME:-$HOME/.cargo}=/cargo"
cargo build --manifest-path "$source_dir/Cargo.toml" --locked -p iceroot-sdk-ffi --release --target wasm32-wasip1
cp "$CARGO_TARGET_DIR/wasm32-wasip1/release/iceroot_sdk_ffi.wasm" "$root/internal/wasm/iceroot_sdk_ffi.wasm"
(cd "$root/internal/wasm" && sha256sum iceroot_sdk_ffi.wasm > SHA256SUMS)
# The source revision and this repository's dispatch reproduce the module.
printf 'sdk-rust %s\n' "$revision" > "$root/internal/wasm/SOURCE"
