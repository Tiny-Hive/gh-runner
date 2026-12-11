FROM golang:1.23-alpine AS build
WORKDIR /app
COPY go.mod ./
RUN go mod download
COPY *.go ./
RUN CGO_ENABLED=0 go build -o deploy-approver .

FROM alpine:3.20
# pinned to the cluster's minor (k3s v1.34.4); kubectl supports +-1 minor. stable.txt was v1.37.4 on 11/12.
ARG KUBECTL_VERSION=v1.34.4
RUN apk add --no-cache curl \
 && curl -fsSLO "https://dl.k8s.io/release/${KUBECTL_VERSION}/bin/linux/amd64/kubectl" \
 && curl -fsSLO "https://dl.k8s.io/release/${KUBECTL_VERSION}/bin/linux/amd64/kubectl.sha256" \
 && echo "$(cat kubectl.sha256)  kubectl" | sha256sum -c - \
 && chmod +x kubectl && mv kubectl /usr/local/bin/ && rm -f kubectl.sha256
COPY --from=build /app/deploy-approver /usr/local/bin/
ENTRYPOINT ["deploy-approver"]
