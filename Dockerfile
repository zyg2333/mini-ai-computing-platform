FROM node:24.14.1-bookworm-slim AS frontend
WORKDIR /web
COPY web/package.json web/package-lock.json ./
RUN npm ci --no-audit
COPY web/ ./
RUN npm run build

FROM golang:1.27.5 AS backend
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd/platform/ ./cmd/platform/
COPY internal/ ./internal/
ARG VERSION=dev
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=${VERSION}" -o /platform ./cmd/platform
RUN mkdir /data

FROM gcr.io/distroless/static-debian13:nonroot
COPY --from=backend /platform /platform
COPY --from=frontend /web/dist/ /web/dist/
COPY --from=backend --chown=nonroot:nonroot /data/ /data/
VOLUME ["/data"]
EXPOSE 8080
ENTRYPOINT ["/platform", "--db", "/data/platform.db", "--web-dir", "/web/dist"]
