# Serveur central de roulette russe (sans fenêtre).
#   docker build -t roulette-server .
#   docker run -d --name roulette -p 7777:7777 roulette-server

FROM golang:1.27 AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY *.go ./
# CGO désactivé : raylib passe par purego et n'est chargé qu'à l'ouverture d'une fenêtre,
# donc le mode -server tourne sans libraylib ni X11/OpenGL.
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/roulette .

# purego a besoin de la glibc (ld-linux, libc.so.6) : image distroless "base", pas "static".
FROM gcr.io/distroless/base-debian12:nonroot
COPY --from=build /out/roulette /roulette
EXPOSE 7777
ENTRYPOINT ["/roulette", "-server"]
CMD ["-port", "7777"]
