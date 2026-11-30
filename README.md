# Roulette russe

Jeu 3D multijoueur en réseau (Go + raylib), vu à la première personne. Un serveur central héberge plusieurs salles. Dans chaque salle, jusqu'à 6 joueurs autour d'une table se passent un revolver chargé d'une seule balle.

## Lancer

```bash
CGO_ENABLED=0 go build -o roulette .                    # Linux
GOOS=windows CGO_ENABLED=0 go build -o roulette.exe .   # Windows
```

Les binaires sont autonomes : raylib y est embarqué (purego, sans CGO), les joueurs n'ont rien à installer.

**Serveur central**, sur une machine joignable par tout le monde (sans fenêtre) :

```bash
./roulette -server -port 7777
```

Sinon, un joueur peut cliquer **Lancer le serveur ici** dans le menu.

**Serveur avec Docker** (le serveur seul, sans fenêtre ni raylib) :

```bash
docker build -t roulette-server .
docker run -d --name roulette --restart unless-stopped -p 7777:7777 roulette-server
docker logs -f roulette      # adresse et port d'écoute
docker stop roulette
```

Pour un autre port : `docker run -d -p 9000:9000 roulette-server -port 9000`. Le port TCP doit être ouvert sur le pare-feu / la box. Les joueurs se connectent à `ip-de-la-machine:7777`.

**Prérequis côté joueurs** : sous Linux, raylib est chargé au lancement de la fenêtre (`libraylib.so.6.2.0`, paquet `raylib` de la distribution). Sous Windows, il faut `raylib.dll` à côté de `roulette.exe`.

**Serveur avec Docker** (le serveur seul, sans fenêtre) :

```bash
docker build -t roulette-server .
docker run -d --name roulette --restart unless-stopped -p 7777:7777 roulette-server
docker logs -f roulette    # port d'écoute
docker stop roulette
```

Pour changer de port : `docker run -d -p 9000:9000 roulette-server -port 9000`. Le port TCP doit être ouvert sur le pare-feu ou la box. Les joueurs se connectent à `ip-de-la-machine:7777`.

**Joueurs** : `./roulette` s'ouvre en plein écran (F11 pour basculer en fenêtré). On tape son pseudo et l'adresse du serveur (`ip:7777`), puis **Se connecter**. Le pseudo, le serveur, la dernière salle, le barillet et le mode hardcore sont gardés entre les lancements, dans `~/.config/roulette/config.json` (`%AppData%\roulette\config.json` sous Windows).

**Salles** : la liste des salles ouvertes s'affiche, et un clic sur une salle permet de la rejoindre. On peut aussi taper un nom pour créer une salle, ou rejoindre celle qui porte ce nom. Le premier joueur de la salle appuie sur ENTRÉE pour lancer la partie. On ne peut pas rejoindre une salle pendant une partie. ÉCHAP ramène à la liste des salles.

En jeu, la souris est capturée et sert à tourner la tête. À ton tour : ESPACE ou clic pour appuyer sur la détente.

- **Barillet tourné à chaque tir** (par défaut) : 1 chance sur 6 à chaque tir.
- **Barillet classique** : la balle se rapproche à chaque clic (le 6ᵉ tir est forcément le bon). Ce réglage est choisi par celui qui crée la salle.

## Mode hardcore (activé par défaut)

Le hardcore est activé par défaut. Au premier lancement, un avertissement s'affiche : ENTRÉE pour le garder, D pour passer en mode démo. Le bouton du menu permet ensuite de changer d'avis, et le réactiver demande une confirmation. Ce choix est sauvegardé.

Si la balle tombe sur un joueur en hardcore, son PC s'éteint immédiatement, sans sauvegarder (`systemctl poweroff -i` sous Linux, `shutdown /s /f /t 0` sous Windows). Le serveur ne fait qu'annoncer le résultat : c'est le client du perdant qui décide de s'éteindre, et seulement si ce joueur a le mode activé. Le mode de chaque joueur est affiché au-dessus de sa tête.

Sans le hardcore (mode démo), le perdant voit un écran noir puis regarde la suite en spectateur.

## Tests

```bash
go test .                                         # 2 salles en parallèle + liste des salles, sauvegarde des réglages
./roulette -server -port 7781 &
./roulette -join 127.0.0.1:7781 -room Test -bot &   # bots : fenêtrés, jamais en hardcore, rien n'est sauvegardé
./roulette -join 127.0.0.1:7781 -room Test -bot
```
