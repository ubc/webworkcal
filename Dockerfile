# syntax=docker/dockerfile:1
FROM golang:1.27-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY *.go ./
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/webworkcal .

FROM gcr.io/distroless/static-debian12:nonroot
ENV GOOGLE_APPLICATION_CREDENTIALS=/app/service-account.json
COPY --from=build /out/webworkcal /app/webworkcal
ENTRYPOINT ["/app/webworkcal"]
