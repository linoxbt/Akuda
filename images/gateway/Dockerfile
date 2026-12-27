# Built from the static binary in bin/, see the Makefile.
FROM gcr.io/distroless/static-debian12:latest
ARG BINARY=akuda-gateway
COPY bin/${BINARY} /bin/akuda-gateway
ENTRYPOINT ["/bin/akuda-gateway"]
