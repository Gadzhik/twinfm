# TwinFM's OSINT toolbox: the command-line OSINT programs in one image,
# each in its own Python environment with the Python it needs (uv fetches
# it), so that their libraries do not clash.
# Built by TwinFM (OSINT panel → Build the toolbox) as twinfm-osint:3.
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

# holehe: on which sites an e-mail address is registered (it does not
# write to the address; -NP skips the password-recovery checks)
RUN uv tool install --python 3.12 holehe

# PhoneInfoga: a phone number's numbering plan and where search engines
# find it; the release binary, its checksum checked
ARG TARGETARCH
RUN apt-get update && apt-get install -y --no-install-recommends curl && rm -rf /var/lib/apt/lists/* \
 && case "${TARGETARCH:-amd64}" in arm64) a=arm64 ;; *) a=x86_64 ;; esac \
 && cd /tmp && base=https://github.com/sundowndev/phoneinfoga/releases/download/v2.11.0 \
 && curl -fsSLO "$base/phoneinfoga_Linux_$a.tar.gz" && curl -fsSLO "$base/phoneinfoga_checksums.txt" \
 && grep " phoneinfoga_Linux_$a.tar.gz\$" phoneinfoga_checksums.txt | sha256sum -c - \
 && tar -xzf "phoneinfoga_Linux_$a.tar.gz" -C /usr/local/bin phoneinfoga \
 && rm -f phoneinfoga_*

# subfinder (subdomains from passive sources), gau (a domain's old URLs
# from the archives) and httpx (what answers on a host over HTTP; as
# httpx-toolkit as Kali names it, httpx being a Python program's name too): the release
# binaries, their checksums checked
RUN apt-get update && apt-get install -y --no-install-recommends unzip && rm -rf /var/lib/apt/lists/* \
 && case "${TARGETARCH:-amd64}" in arm64) a=arm64 ;; *) a=amd64 ;; esac \
 && cd /tmp && gh=https://github.com \
 && curl -fsSLO "$gh/projectdiscovery/subfinder/releases/download/v2.17.0/subfinder_2.17.0_linux_$a.zip" \
 && curl -fsSLO "$gh/projectdiscovery/subfinder/releases/download/v2.17.0/subfinder_2.17.0_checksums.txt" \
 && grep " subfinder_2.17.0_linux_$a.zip\$" subfinder_2.17.0_checksums.txt | sha256sum -c - \
 && unzip -o "subfinder_2.17.0_linux_$a.zip" subfinder -d /usr/local/bin \
 && curl -fsSLO "$gh/lc/gau/releases/download/v2.2.4/gau_2.2.4_linux_$a.tar.gz" \
 && curl -fsSLO "$gh/lc/gau/releases/download/v2.2.4/gau_2.2.4_checksums.txt" \
 && grep " gau_2.2.4_linux_$a.tar.gz\$" gau_2.2.4_checksums.txt | sha256sum -c - \
 && tar -xzf "gau_2.2.4_linux_$a.tar.gz" -C /usr/local/bin gau \
 && curl -fsSLO "$gh/projectdiscovery/httpx/releases/download/v1.13.1/httpx_1.13.1_linux_$a.zip" \
 && curl -fsSLO "$gh/projectdiscovery/httpx/releases/download/v1.13.1/httpx_1.13.1_checksums.txt" \
 && grep " httpx_1.13.1_linux_$a.zip\$" httpx_1.13.1_checksums.txt | sha256sum -c - \
 && unzip -o "httpx_1.13.1_linux_$a.zip" httpx -d /tmp/httpx && mv /tmp/httpx/httpx /usr/local/bin/httpx-toolkit \
 && rm -rf /tmp/httpx "subfinder_2.17.0_linux_$a.zip" subfinder_2.17.0_checksums.txt "gau_2.2.4_linux_$a.tar.gz" gau_2.2.4_checksums.txt "httpx_1.13.1_linux_$a.zip" httpx_1.13.1_checksums.txt

# a check that every program starts
RUN exiftool -ver && sherlock --version && maigret --version && theHarvester -h > /dev/null \
 && spiderfoot -h > /dev/null && recon-ng --version && holehe -h > /dev/null && phoneinfoga version \
 && subfinder -version && gau --version && httpx-toolkit -version

LABEL io.twinfm.osint="3"
WORKDIR /data
