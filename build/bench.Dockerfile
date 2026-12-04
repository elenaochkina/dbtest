# Image for cmd/bench, which builds tables, runs pgbench or HammerDB once, or
# searches for the client count with the most throughput.
#
FROM golang:1.25 AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -o /out/bench ./cmd/bench

FROM tpcorg/hammerdb:v6.1.1-postgres AS hammerdb

FROM postgres:18
COPY --from=hammerdb /home/hammerdb /opt/hammerdb
COPY --from=build /out/bench /usr/local/bin/bench
ENTRYPOINT ["bench"]
