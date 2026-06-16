FROM golang:1.23-alpine AS build
WORKDIR /app
COPY go.mod ./
RUN go mod download
COPY main.go ./
RUN CGO_ENABLED=0 go build -o deploy-approver .

FROM alpine:3.20
RUN apk add --no-cache curl \
 && curl -LO "https://dl.k8s.io/release/$(curl -sL https://dl.k8s.io/release/stable.txt)/bin/linux/amd64/kubectl" \
 && chmod +x kubectl && mv kubectl /usr/local/bin/
COPY --from=build /app/deploy-approver /usr/local/bin/
ENTRYPOINT ["deploy-approver"]
