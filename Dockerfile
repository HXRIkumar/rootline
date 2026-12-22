# The services that run in the cluster. All are pure Go, so the image holds nothing else.
FROM golang:1.27-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/ ./cmd/intake ./cmd/correlator ./cmd/operator

FROM scratch
COPY --from=build /out/ /
USER 65532
