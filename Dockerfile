FROM golang:1.25-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -o /out/catalog-quality ./cmd/catalog-quality

FROM alpine:3.20
COPY --from=build /out/catalog-quality /usr/local/bin/catalog-quality
EXPOSE 8088
ENTRYPOINT ["catalog-quality"]
