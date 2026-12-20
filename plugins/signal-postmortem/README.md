# signal-postmortem

Regroupe les résultats à cinq jours et la précision des signaux par source.

Plugin Go autonome, protocole 1.0. Compatible avec le cœur à partir de 1.0.0-beta et avant 2.0.0. Le fichier VERSION indique la version du plugin. Voir [le guide](SKILL.md) et le manifeste pour les champs, les contraintes et l’exemple.

Depuis la racine du dépôt avec Go 1.26, exécuter les tests et compiler dans un nouveau répertoire temporaire.

```sh
(cd plugins/signal-postmortem && go test -race ./... && go vet ./...)
go test -count=1 ./internal/mcpserver -run '^TestSkillReferenceGo$/^signal-postmortem$'
scripts/build-plugin.sh signal-postmortem "$(mktemp -d)"
```

Le plugin lit une requête JSON sur l’entrée standard. Il ne requiert ni Python, ni clé, ni réseau. Aucune installation ou approbation persistante pendant ces tests. La licence MIT des sources Python adaptées est conservée dans [LICENSE](LICENSE).
