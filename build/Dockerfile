FROM golang:1.25.8 AS builder

WORKDIR /app

COPY go.mod go.sum ./

RUN go mod download

COPY . .

RUN CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -ldflags="-w -s" -o ./yapnesia ./cmd/yapnesia
RUN chmod +x ./yapnesia

RUN addgroup yapnesia &&  \
    adduser --ingroup yapnesia --uid 19998 --shell /bin/false yapnesia &&  \
    grep '^yapnesia:' /etc/passwd > /etc/passwd_yapnesia

FROM scratch

# Copy CA certificates from builder image for proper HTTPS support
COPY --from=builder /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/
COPY --from=builder --chown=19998:19998 /tmp/ /tmp/

COPY --from=builder /etc/passwd_yapnesia /etc/passwd
COPY --from=builder /app/yapnesia /bin/yapnesia
COPY --from=builder /app/LICENSE /usr/share/licenses/yapnesia/LICENSE
COPY --from=builder /app/internal/infrastructure/LOGO_NOTICES.txt /usr/share/licenses/yapnesia/LOGO_NOTICES.txt

ENV HOME=/tmp

USER yapnesia

CMD ["/bin/yapnesia"]
