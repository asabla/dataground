# The upstream gateway no longer bundles the Docker compute driver.
# This Desktop revision locks the OpenShell crates to the v0.1.14 commit.
FROM rust:1.99.1-trixie@sha256:8a4e90c7946b74626488b1446f712c0fe0ed1a596cbd3d871684bc9c5433ae07 AS driver
WORKDIR /src
ADD --checksum=sha256:fb11f34cd1b915c916df5cbde41ac2f47ccc418d0e5614b7d5a88cd7ccc30f92 https://codeload.github.com/ai-openshell/desktop/tar.gz/a3843cb1cce87f50683cc5cda7e37bec01b6697a /tmp/desktop.tar.gz
RUN tar -xzf /tmp/desktop.tar.gz --strip-components=1 \
    && grep -Fx 'source = "git+https://github.com/ai-openshell/openshell#7cccb5afd881b06427c0aa0f053f8e429befd348"' Cargo.lock \
    && RUSTUP_TOOLCHAIN=1.99.1 CARGO_NET_GIT_FETCH_WITH_CLI=true CARGO_PROFILE_RELEASE_OPT_LEVEL=1 \
       cargo build --locked --release --bin openshell-driver-docker

FROM quay.io/ai-openshell/sandbox@sha256:a8eca740f677d1ca166bb9862a86f903e3f17eb02f83f11c427c78d9e4f9200d AS runtime

FROM quay.io/ai-openshell/gateway@sha256:cfb6297d0d09857f8a1677a9c5bc264f49e0a8ed1c4bf01b0eb671aa74fd00d3
COPY --from=driver /src/target/release/openshell-driver-docker /usr/local/libexec/openshell-driver-docker
COPY --from=runtime /openshell-sandbox /usr/local/libexec/openshell-sandbox
