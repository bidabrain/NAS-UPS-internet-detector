FROM --platform=$BUILDPLATFORM node:22-alpine AS ui
WORKDIR /app
COPY package*.json ./
RUN npm ci --no-audit --no-fund
COPY index.html vite.config.mjs App.vue main.ts style.css ./
RUN npx vite build

FROM --platform=$BUILDPLATFORM golang:1.25-alpine AS build
WORKDIR /app
COPY go.mod go.sum ./
RUN go mod download
COPY *.go ./
RUN go test ./...
ARG TARGETARCH
RUN CGO_ENABLED=0 GOOS=linux GOARCH=$TARGETARCH go build -trimpath -ldflags="-s -w" -o /guard .

FROM alpine:3.23
RUN apk add --no-cache iproute2 iputils-ping ca-certificates tzdata && mkdir /data
COPY --from=build /guard /guard
COPY --from=ui /app/dist /web
EXPOSE 9527
ENTRYPOINT ["/guard"]
