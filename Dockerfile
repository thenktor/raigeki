FROM golang:1.27 AS backend

ARG RAIGEKI_VERSION
ENV CGO_ENABLED=0
ENV GOOS=linux

WORKDIR /app

COPY go.mod go.sum ./
RUN go mod download

COPY . .

RUN go build -ldflags "-X codeberg.org/unixery/buildinfo.GitTag=$RAIGEKI_VERSION" -o app .


FROM debian:bookworm-slim AS final

WORKDIR /app

# The binary is static, so only the trust store is needed for HTTPS to the
# image sources. Time zone data is embedded (time/tzdata).
RUN apt-get update && \
	apt-get install -y --no-install-recommends ca-certificates && \
	rm -rf /var/lib/apt/lists/*

COPY --from=backend /app/app ./app

EXPOSE 4110

# The server is a command of its own. CMD is only the default: "docker run <image>
# check" still reaches the maintenance commands.
ENTRYPOINT ["./app"]
CMD ["server"]
