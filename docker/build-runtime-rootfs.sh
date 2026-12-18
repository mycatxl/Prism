#!/bin/sh
set -eu

runtime_root="$1"
target_arch="$2"
target_keys="$3"
target_repositories="$4"

case "$target_arch" in
  amd64) apk_arch=x86_64 ;;
  arm64) apk_arch=aarch64 ;;
  *)
    printf 'unsupported TARGETARCH: %s\n' "$target_arch" >&2
    exit 1
    ;;
esac

apk --root "$runtime_root" --initdb --arch "$apk_arch" \
  --keys-dir "$target_keys" \
  --repositories-file "$target_repositories" \
  --no-cache --scripts=no add alpine-baselayout busybox ca-certificates-bundle tzdata su-exec

/bin/busybox --install -s "$runtime_root/bin"
/bin/busybox --install -s "$runtime_root/sbin"

printf '%s\n' 'prism:x:100:101::/var/lib/prism:/sbin/nologin' >> "$runtime_root/etc/passwd"
printf '%s\n' 'prism:x:101:prism' >> "$runtime_root/etc/group"
printf '%s\n' 'prism:!:0:0:99999:7:::' >> "$runtime_root/etc/shadow"

mkdir -p "$runtime_root/var/cache/prism" "$runtime_root/var/lib/prism" "$runtime_root/var/log/prism"
chown -R 100:101 "$runtime_root/var/cache/prism" "$runtime_root/var/lib/prism" "$runtime_root/var/log/prism"
