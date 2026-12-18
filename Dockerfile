FROM golang:1.23-alpine AS build
WORKDIR /src
COPY go.mod ./
COPY *.go ./
COPY web ./web
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /museng .

FROM alpine:3.20
WORKDIR /app
COPY --from=build /museng /usr/local/bin/museng
EXPOSE 8787
VOLUME /data
ENV MUSENG_DATA=/data
ENTRYPOINT ["museng"]
CMD ["serve", "--host", "0.0.0.0", "--port", "8787", "--data", "/data"]
