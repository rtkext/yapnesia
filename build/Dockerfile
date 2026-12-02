FROM golang:1.25.5 AS builder

WORKDIR /app

# Configure git and Go for private repos
ENV GOPRIVATE=git.p.rtsl.onl

COPY go.mod go.sum ./

# Use build secret for private repo authentication
RUN --mount=type=secret,id=netrc,target=/root/.netrc go mod download


COPY . .

RUN CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -ldflags="-w -s" -o ./ass ./cmd/ass/main.go
RUN chmod +x ./ass

RUN addgroup ass &&  \
    adduser --ingroup ass --uid 19998 --shell /bin/false ass &&  \
    cat /etc/passwd | grep ass > /etc/passwd_ass

FROM scratch

# Copy CA certificates from builder image for proper HTTPS support
COPY --from=builder /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/
COPY --from=builder --chown=19998:19998 /tmp/ /tmp/

COPY --from=builder /etc/passwd_ass /etc/passwd
COPY --from=builder /app/ass /bin/ass

ENV HOME=/tmp

USER ass

CMD ["/bin/ass", "run"]
