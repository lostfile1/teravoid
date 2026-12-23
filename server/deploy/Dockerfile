# TeraVoid in a container. From the server folder:
#
#   docker build -f deploy/Dockerfile -t teravoid .
#   docker run -d --name teravoid --restart unless-stopped -p 7777:7777 -v teravoid-data:/data teravoid
#
# The world and settings live in the "teravoid-data" volume. To change
# settings:   docker exec -it teravoid vi /data/server.conf   then   docker restart teravoid
# A container has no terminal to type "admin 1" into: join once, type /key in
# the game, and put the first 16 characters after  owner =  in server.conf.

FROM golang:1.23-alpine AS build
WORKDIR /src
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /teravoid-server .

FROM alpine:3.20
RUN adduser -D -H -u 10001 teravoid && mkdir /data && chown teravoid /data
COPY --from=build /teravoid-server /usr/local/bin/teravoid-server
USER teravoid
VOLUME /data
EXPOSE 7777
# the server saves the world when it is asked to stop
STOPSIGNAL SIGTERM
ENTRYPOINT ["/usr/local/bin/teravoid-server", "-data", "/data"]
