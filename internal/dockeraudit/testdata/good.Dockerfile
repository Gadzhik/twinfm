FROM golang:1.27 AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN --mount=type=secret,id=token go build -o /app .

FROM gcr.io/distroless/static:nonroot@sha256:0000000000000000000000000000000000000000000000000000000000000000
ARG VERSION
ENV DB_PASSWORD=${DB_PASSWORD} PASSWORD_FILE=/run/secrets/db
ADD --checksum=sha256:00 https://example.invalid/tool.tar.gz /opt/
COPY --from=build /app /app
USER 65532
ENTRYPOINT ["/app"]
