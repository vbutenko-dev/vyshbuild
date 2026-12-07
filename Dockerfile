FROM golang:1.26 AS build
WORKDIR /src
COPY go.mod ./
COPY cmd/ cmd/
COPY internal/ internal/
ARG SERVICE
RUN CGO_ENABLED=0 go build -trimpath -o /out/server ./cmd/${SERVICE} && mkdir /out/data /out/tmp

FROM scratch
COPY --from=build /out/server /server
COPY --from=build --chown=65532:65532 /out/data /data
COPY --from=build --chown=65532:65532 /out/tmp /tmp
USER 65532:65532
ENTRYPOINT ["/server"]
