# TwinFM's OSINT toolbox: the command-line OSINT programs in one image,
# each in its own Python environment with the Python it needs (uv fetches
# it), so that their libraries do not clash.
# Built by TwinFM (OSINT panel → Build the toolbox) as twinfm-osint:1.
FROM debian:trixie-slim

COPY --from=ghcr.io/astral-sh/uv:latest /uv /uvx /usr/local/bin/
ENV UV_PYTHON_INSTALL_DIR=/opt/python UV_TOOL_DIR=/opt/tools UV_TOOL_BIN_DIR=/usr/local/bin UV_LINK_MODE=copy

RUN apt-get update \
 && apt-get install -y --no-install-recommends libimage-exiftool-perl git ca-certificates \
 && rm -rf /var/lib/apt/lists/*

# Sherlock and Maigret: accounts by user name
RUN uv tool install --python 3.12 sherlock-project
RUN uv tool install --python 3.12 maigret

# theHarvester: subdomains, hosts and e-mail addresses of a domain
RUN uv tool install --python 3.14 git+https://github.com/laramies/theHarvester

# SpiderFoot: automatic collection from many sources
RUN git clone --depth 1 https://github.com/smicallef/spiderfoot /opt/spiderfoot \
 && uv venv --python 3.11 /opt/spiderfoot/venv \
 && VIRTUAL_ENV=/opt/spiderfoot/venv uv pip install -r /opt/spiderfoot/requirements.txt \
 && printf '#!/bin/sh\ncd /opt/spiderfoot && exec /opt/spiderfoot/venv/bin/python sf.py "$@"\n' > /usr/local/bin/spiderfoot \
 && chmod +x /usr/local/bin/spiderfoot

# Recon-ng: a console of reconnaissance modules
RUN git clone --depth 1 https://github.com/lanmaster53/recon-ng /opt/recon-ng \
 && uv venv --python 3.11 /opt/recon-ng/venv \
 && VIRTUAL_ENV=/opt/recon-ng/venv uv pip install -r /opt/recon-ng/REQUIREMENTS \
 && printf '#!/bin/sh\ncd /opt/recon-ng && exec /opt/recon-ng/venv/bin/python recon-ng "$@"\n' > /usr/local/bin/recon-ng \
 && chmod +x /usr/local/bin/recon-ng

# a check that every program starts
RUN exiftool -ver && sherlock --version && maigret --version && theHarvester -h > /dev/null \
 && spiderfoot -h > /dev/null && recon-ng --version

LABEL io.twinfm.osint="1"
WORKDIR /data
