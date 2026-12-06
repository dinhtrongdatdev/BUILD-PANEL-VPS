# A throwaway "blank VPS": Ubuntu with systemd as PID 1 and an SSH server,
# as close to a fresh cloud image as a container gets. Used to run the real
# installer end to end. Needs --privileged (systemd, nftables).
#
# oathtool and netcat are test tooling only (to generate TOTP codes and probe
# ports); the installer itself must not rely on them.
ARG UBUNTU=24.04
FROM ubuntu:${UBUNTU}

ENV container=docker DEBIAN_FRONTEND=noninteractive

RUN apt-get update \
 && apt-get install -y --no-install-recommends \
      systemd systemd-sysv dbus openssh-server curl ca-certificates iproute2 procps sudo \
      oathtool netcat-openbsd \
 && rm -rf /var/lib/apt/lists/* \
 && systemctl mask getty.target console-getty.service systemd-logind.service \
      systemd-resolved.service systemd-timesyncd.service systemd-udevd.service \
      sys-kernel-config.mount sys-kernel-debug.mount sys-kernel-tracing.mount \
 && systemctl enable ssh.service

STOPSIGNAL SIGRTMIN+3
CMD ["/sbin/init"]
