FROM --platform=$BUILDPLATFORM alpine:3.23@sha256:469c9ea410b9215eaee7976ba6c0639039b444be8e5d638f7abbada189971eb2 AS unpack
ARG TARGETARCH
COPY SwiftERP-server-linux-${TARGETARCH}.tar.gz /package.tar.gz
RUN mkdir -p /opt/swifterp /var/lib/swifterp && tar -xzf /package.tar.gz -C /opt/swifterp

FROM alpine:3.23@sha256:469c9ea410b9215eaee7976ba6c0639039b444be8e5d638f7abbada189971eb2
LABEL org.opencontainers.image.source="https://github.com/CareCheng/SwiftERP"
COPY --from=unpack /opt/swifterp /opt/swifterp
COPY --from=unpack --chown=10001:10001 /var/lib/swifterp /var/lib/swifterp
USER 10001:10001
VOLUME /var/lib/swifterp
EXPOSE 8443
ENTRYPOINT ["/opt/swifterp/swifterp-launcher", "-state", "/var/lib/swifterp"]
