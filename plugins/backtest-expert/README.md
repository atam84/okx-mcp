# backtest-expert

Évalue cinq dimensions d’un backtest Spot ou perpétuel et la résistance aux coûts.

Plugin Go autonome, protocole 1.0. Compatible avec le cœur à partir de 1.0.0-beta et avant 2.0.0. Le fichier VERSION indique la version du plugin. Voir [le guide](SKILL.md) et le manifeste pour les champs, les contraintes et l’exemple.

Depuis la racine du dépôt avec Go 1.26, exécuter les tests et compiler dans un nouveau répertoire temporaire.

```sh
(cd plugins/backtest-expert && go test -race ./... && go vet ./...)
go test -count=1 ./internal/mcpserver -run '^TestSkillReferenceGo$/^backtest-expert$'
scripts/build-plugin.sh backtest-expert "$(mktemp -d)"
```

Le plugin lit une requête JSON sur l’entrée standard. Il ne requiert ni Python, ni clé, ni réseau. Aucune installation ou approbation persistante pendant ces tests. La licence MIT des sources Python adaptées est conservée dans [LICENSE](LICENSE).
