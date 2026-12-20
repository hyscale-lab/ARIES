# OpenClaw on Amazon Linux 2023, with a Node that uses AWS's snapshot-safe
# OpenSSL. The official Node in OpenClaw's image has its own OpenSSL built in
# (node_shared_openssl is false), so replacing the system library there would
# change nothing.
#
# The library reseeds when the counter in /dev/sysgenid changes, and silently
# does nothing if it never does. The guest agent raises it after each restore
# with sysgenid-bump; the guest kernel needs CONFIG_SYSGENID.
#
#   docker build -t openclaw-snapsafe --build-arg OPENCLAW=IMAGE -f snapsafe.Dockerfile .
ARG OPENCLAW
FROM ${OPENCLAW} AS openclaw

FROM public.ecr.aws/amazonlinux/amazonlinux:2023 AS bump
RUN dnf -y -q install gcc
COPY sysgenid-bump.c /
RUN gcc -O2 -Wall -o /sysgenid-bump /sysgenid-bump.c

FROM public.ecr.aws/amazonlinux/amazonlinux:2023
RUN dnf -y -q swap --allowerasing openssl-libs openssl-snapsafe-libs && \
    dnf -y -q install nodejs24 git-core openssh-clients util-linux iproute hostname procps-ng shadow-utils tar && \
    dnf clean all && \
    groupadd -g 1000 node && useradd -u 1000 -g 1000 -m node && \
    test "$(node -p process.config.variables.node_shared_openssl)" = true
COPY --from=openclaw /app /app
COPY --from=openclaw --chown=1000:1000 /home/node /home/node
RUN ln -s /app/openclaw.mjs /usr/local/bin/openclaw
COPY --from=bump /sysgenid-bump /usr/local/sbin/sysgenid-bump
COPY uncached-random.js /usr/local/lib/uncached-random.js
ENV NODE_ENV=production
ENV NODE_OPTIONS=--require=/usr/local/lib/uncached-random.js
WORKDIR /app
USER node
