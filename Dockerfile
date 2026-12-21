#############      builder                                  #############
FROM golang:1.26.10 AS builder

WORKDIR /go/src/github.com/gardener/machine-controller-manager
COPY . .

RUN --mount=type=cache,target="/root/.cache/go-build" .ci/build

#############      base                                     #############
FROM gcr.io/distroless/static-debian13:nonroot@sha256:8ce6dd87e9823c5b48dcfb2c8604714ccb351ce59607327bcc4957448da279b5 AS base
WORKDIR /

#############      machine-controller-manager               #############
FROM base AS machine-controller-manager

COPY --from=builder /go/src/github.com/gardener/machine-controller-manager/bin/machine-controller-manager /machine-controller-manager
ENTRYPOINT ["/machine-controller-manager"]
