FROM node:24-bookworm-slim@sha256:f3690d9da7fcdea20facb2f14f08cbd0f6e442164d8b4bae44f11e850597b48f AS node_tools
FROM rust:1.95-slim-bookworm@sha256:d7482085ff5b415f84dba5647ae71606650bdef00db7aeb69f4b3d170c3e4082

COPY --from=node_tools /usr/local/bin/node /usr/local/bin/
COPY --from=node_tools /usr/local/lib/node_modules /usr/local/lib/node_modules
RUN ln -s ../lib/node_modules/npm/bin/npm-cli.js /usr/local/bin/npm \
    && ln -s ../lib/node_modules/npm/bin/npx-cli.js /usr/local/bin/npx
COPY install-linux-dependencies.sh /tmp/install-linux-dependencies.sh
RUN --mount=type=cache,id=swifterp-bookworm-debs,target=/var/cache/swifterp,sharing=locked \
    /bin/sh /tmp/install-linux-dependencies.sh && rm /tmp/install-linux-dependencies.sh
RUN curl --fail --show-error --silent --location https://go.dev/dl/go1.27.2.linux-amd64.tar.gz -o /tmp/go.tgz \
    && echo 'ecbadb99091a3f46e31f5f934b068b1864eafa7995211b39eaddf76996045fe5  /tmp/go.tgz' | sha256sum -c - \
    && tar -C /usr/local -xzf /tmp/go.tgz && rm /tmp/go.tgz

ENV PATH="/usr/local/go/bin:${PATH}"
WORKDIR /work
