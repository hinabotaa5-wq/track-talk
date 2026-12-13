FROM --platform=$BUILDPLATFORM golang:1.27.5-alpine@sha256:373193bcdbf03ded14f4fce730caddd5fd877bebf719d7829c50a75589e45c8d AS build
ARG TARGETOS
ARG TARGETARCH
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} go build -o /api ./cmd/api \
 && CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} go build -o /importmajors ./cmd/importmajors \
 && CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} go build -o /importcompetitions ./cmd/importcompetitions \
 && CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} go build -o /budgetstop ./cmd/budgetstop \
 && CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} go build -o /dbmigrate ./cmd/dbmigrate \
 && CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} go build -o /monthlyrates ./cmd/monthlyrates

FROM alpine:3.24@sha256:f59abe656b692d901e184be3445e084786602108599d2a51d229c0f5a48c71bf
RUN apk add --no-cache ca-certificates \
 && adduser -D -H -u 10001 app
WORKDIR /app
COPY --from=build /api /app/api
COPY --from=build /importmajors /app/importmajors
COPY --from=build /importcompetitions /app/importcompetitions
COPY --from=build /budgetstop /app/budgetstop
# 本番 DB の migration を当てる Cloud Run Job（track-talk-db-migrate）用。API と同じイメージを --command で使う。
COPY --from=build /dbmigrate /app/dbmigrate
COPY --from=build /monthlyrates /app/monthlyrates
EXPOSE 8080
ENV API_ADDR=:8080
# このイメージは Cloud Run などの本番で動かす前提なので、ローカル以外の DB への接続を許可する。
# go run で直接起動する開発時はこの値が無く、ローカル DB 以外には接続できない。
ENV ALLOW_REMOTE_DB=1
# root では動かさない(ファイルに書かないので、書き込みの権限もいらない)。
USER app
CMD ["/app/api"]
