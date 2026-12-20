# count-samples

Plugin de démonstration en Go. Il compte chaque élément direct d’un tableau, y compris les valeurs nulles, les objets et les sous-tableaux. Un tableau vide donne zéro. Une entrée absente ou nulle est refusée.

Depuis ce dossier, lancer `go test -race ./...`, `go vet ./...` et `go build -o /chemin/vers/plugin .` pour compiler le programme seul avec le SDK du dépôt.

Pour un paquet local complet, lancer `scripts/build-plugin.sh count-samples /chemin/vers/plugins` depuis la racine du dépôt. Le script crée le sous-dossier `count-samples` avec un manifeste adapté à la cible. Le répertoire de destination doit être distinct des sources. Voir [SKILL.md](SKILL.md) pour le contrat d’utilisation.
