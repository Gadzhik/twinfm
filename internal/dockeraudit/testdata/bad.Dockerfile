# syntax=docker/dockerfile:1
FROM golang AS build
WORKDIR /src
COPY . .
RUN go build -o /app .

FROM ubuntu:latest
ENV DB_PASSWORD=hunter2 \
    APP_MODE=prod
ARG API_TOKEN=made-up-token-value
RUN apt-get update && apt-get install -y openssh-server && \
    curl -fsSL https://get.example.invalid/install.sh | bash
RUN wget --no-check-certificate https://example.invalid/x.tgz && chmod -R 777 /opt
ADD https://example.invalid/tool.tar.gz /opt/
COPY id_rsa /root/.ssh/id_rsa
COPY --from=build /app /app
EXPOSE 22 8080
CMD ["/app"]
