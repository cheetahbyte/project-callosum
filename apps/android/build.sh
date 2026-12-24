#!/bin/bash
set -euo pipefail

cd -P -- "$(dirname -- "$0")"

target="android"
abis=("arm64" "amd64")
extra=()
for arg in "$@"; do
    case "$arg" in
        arm64|amd64|arm)
            target="android/$arg"
            abis=("$arg")
            ;;
        --debug|-debug) extra+=(-debug) ;;
        *) echo "usage: $0 [arm64|amd64|arm] [--debug]" >&2; exit 2 ;;
    esac
done

android_sdk="${ANDROID_HOME:-${ANDROID_SDK_ROOT:-$HOME/Library/Android/sdk}}"
ndk="${ANDROID_NDK_HOME:-}"
if [[ -z $ndk ]]; then
    ndk="$(ls -d "$android_sdk"/ndk/* 2>/dev/null | sort -V | tail -n 1 || true)"
fi
if [[ -z $ndk ]]; then
    echo "android NDK not found under $android_sdk/ndk" >&2
    exit 1
fi
ndk_bin="$(ls -d "$ndk"/toolchains/llvm/prebuilt/*/bin 2>/dev/null | head -n 1)"

revision=bc5cbdd322e0d9ac3672330e5dfdc04ad0d84832fde1377393d4bfeb186bfbe5
source="$PWD/.build/bot-mascot"
if [[ ! -d $source/.git ]]; then
    mkdir -p -- "$source"
    git -C "$source" init --quiet --object-format=sha256
    git -C "$source" remote add origin https://github.com/orbiq-one/bot-mascot.git
fi
if [[ "$(git -C "$source" rev-parse HEAD 2>/dev/null || true)" != "$revision" ]]; then
    git -C "$source" fetch --quiet --depth 1 origin "$revision"
    git -C "$source" checkout --quiet --force --detach FETCH_HEAD
fi

jni_root="$PWD/native/kotlin/src/main/jniLibs"
for abi in "${abis[@]}"; do
    case "$abi" in
        arm64)
            rust_target="aarch64-linux-android"
            android_abi="arm64-v8a"
            clang="$ndk_bin/aarch64-linux-android26-clang"
            linker_env="CARGO_TARGET_AARCH64_LINUX_ANDROID_LINKER"
            rustflags_env="CARGO_TARGET_AARCH64_LINUX_ANDROID_RUSTFLAGS"
            ;;
        amd64)
            rust_target="x86_64-linux-android"
            android_abi="x86_64"
            clang="$ndk_bin/x86_64-linux-android26-clang"
            linker_env="CARGO_TARGET_X86_64_LINUX_ANDROID_LINKER"
            rustflags_env="CARGO_TARGET_X86_64_LINUX_ANDROID_RUSTFLAGS"
            ;;
        arm)
            rust_target="armv7-linux-androideabi"
            android_abi="armeabi-v7a"
            clang="$ndk_bin/armv7a-linux-androideabi26-clang"
            linker_env="CARGO_TARGET_ARMV7_LINUX_ANDROIDEABI_LINKER"
            rustflags_env="CARGO_TARGET_ARMV7_LINUX_ANDROIDEABI_RUSTFLAGS"
            ;;
    esac
    library="$PWD/.build/rust/$rust_target/release/libbot_mascot_ffi.so"
    if [[ ! -f $library || $(cat "$library.revision" 2>/dev/null || true) != "$revision" ]]; then
        rustup target add "$rust_target" >/dev/null
        (
            cd "$source"
            export "$linker_env=$clang"
            export "$rustflags_env=-C link-arg=-Wl,-z,max-page-size=16384"
            export CC="$clang"
            export AR="$ndk_bin/llvm-ar"
            cargo rustc --locked --release -p bot-mascot-ffi --lib --crate-type cdylib \
                --target-dir "$PWD/../rust" --target "$rust_target"
        )
        printf '%s' "$revision" > "$library.revision"
    fi
    mkdir -p -- "$jni_root/$android_abi"
    cp -- "$library" "$jni_root/$android_abi/libbot_mascot_ffi.so"
done

exec go tool mygo build -platform "$target" ${extra[@]+"${extra[@]}"}
