ARG BUILD_FROM=ghcr.io/home-assistant/amd64-base-debian:trixie-2026.11.1
ARG GO_VERSION=1.22
FROM golang:${GO_VERSION} AS build
ARG VERSION=0.0.0-dev
WORKDIR /src/dashboard
COPY installer/webui/ /src/installer/webui/
COPY dashboard/ ./
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-X main.buildVersion=${VERSION}" -o /out/energy-node-dashboard ./cmd/dashboard

# The installed state with the changelog, a Pi gets it from the bootstrap. The
# Versions page and the tours read it.
FROM python:3.12 AS state
COPY . /repo
RUN python3 /repo/scripts/build/make_image_state.py --repo /repo --out /out --installed automation

FROM ${BUILD_FROM}
ARG VERSION=0.0.0-dev
ARG PAHO_MQTT_VERSION=2.2.0
ARG WEBSOCKET_CLIENT_VERSION=1.9.2
RUN apt-get update && apt-get install -y --no-install-recommends python3 python3-pip mosquitto mosquitto-clients jq procps iproute2 \
    && rm -rf /var/lib/apt/lists/* \
    && groupadd -g 1000 energynode && useradd -u 1000 -g 1000 -M -s /usr/sbin/nologin energynode
COPY libs/energy_node_common /tmp/energy_node_common
RUN pip install --break-system-packages --no-cache-dir "paho-mqtt==${PAHO_MQTT_VERSION}" "websocket-client==${WEBSOCKET_CLIENT_VERSION}" /tmp/energy_node_common && rm -rf /tmp/energy_node_common
COPY services/automation/ /opt/energy-node/automation/
COPY services/apsystems_ez1/manifest.json /opt/energy-node/manifests/apsystems.json
COPY services/automation/manifest.json /opt/energy-node/manifests/automation.json
COPY services/battery_soc/manifest.json /opt/energy-node/manifests/battery_soc.json
COPY services/shelly/manifest.json /opt/energy-node/manifests/shelly.json
COPY services/trucki/manifest.json /opt/energy-node/manifests/trucki.json
COPY services/tuya_mqtt/manifest.json /opt/energy-node/manifests/tuya.json
COPY --from=build /out/energy-node-dashboard /usr/local/bin/energy-node-dashboard
COPY --from=state /out /opt/energy-node/state
COPY container/config.template.json /etc/energy-node/config.template.json
COPY container/rootfs/ /
ENV ENERGY_NODE_FORM=addon
ENV ENERGY_NODE_INSTALLER_STATE_DIR=/opt/energy-node/state
ENV PATH=/command:$PATH
LABEL io.hass.type=addon io.hass.version=${VERSION}
