# SDK Go des plugins OKX MCP

[English](README.md) · **Français**

Le SDK échange une requête et une réponse JSON sur les flux standard. Il fonctionne en RO et en RW, sans accès au compte ni opération de trading. Voir [le tutoriel](../../README.fr.md#créer-un-plugin-go), [le compteur](../../plugins/count-samples/main.go) et [ses tests](../../plugins/count-samples/main_test.go).

Module `github.com/atam84/okx-mcp/sdk/go`, paquet `plugin`, protocole 1.0. Développement depuis le dépôt avec Go 1.26 ou supérieur. Aucune publication du SDK n’est requise.

Pour un module dans `plugins/<id>/`, ajouter dans son `go.mod` les deux directives suivantes.

```go
require github.com/atam84/okx-mcp/sdk/go v0.0.0
replace github.com/atam84/okx-mcp/sdk/go => ../../sdk/go
```

- Écrire une fonction `func(I) (O, error)` avec des objets JSON pour l’entrée et le résultat. Valider les champs requis et les invariants métier dans la fonction. Les schémas du manifeste sont contrôlés séparément par le cœur.
- Appeler `plugin.Main("mon-id", analyse)` depuis le programme principal. La sortie standard est réservée à la réponse. `plugin.Handle` accepte un lecteur et un écrivain pour les tests en mémoire.
- Chaque requête se termine par une fin de flux. Limites de 256 Kio en entrée, 1 Mio en sortie et 64 niveaux d’imbrication. Une demande invalide ou une écriture impossible produit une erreur de transport. Une erreur métier produit une réponse générique sans le message interne. Pour désigner le champ refusé, renvoyer `plugin.Invalid("timestamp_required", "theses[%d].at", i)` : la réponse porte le chemin et la règle en snake_case, jamais le message ni les valeurs reçues. Un chemin ou une règle hors du motif autorisé revient à l’erreur générique.
- Importer le sous-paquet `plugintest` et appeler `plugintest.Check(t, "mon-id", analyse, entrée, résultatAttendu)` avec des structures typées. Il vérifie le résultat après un aller-retour JSON, le refus d’un autre identifiant ou protocole, des doublons et des documents concaténés. Ajouter les tests de domaine propres au plugin.

Le plugin n’ouvre jamais les fichiers SQLite d’okx-mcp : le cœur les lit et transmet ce que déclare le manifeste. [Choisir d’où viennent les données](../../README.fr.md#choisir-doù-viennent-les-données) avant d’écrire la fonction : `plugin.Main` pour des données envoyées par l’appelant, `plugin.MainMarket` pour les bougies, tickers, actualités et déblocages, `plugin.MainDetector` pour la veille.

Un [détecteur en plugin](../../README.fr.md#détecteurs-en-plugin) pour la liste de veille déclare la capacité `watch-detector` et appelle `plugin.MainDetector("mon-id", detect)` avec `func(plugin.Watch, P) (plugin.DetectorOutput, error)` : le passage arrive dans `plugin.Watch` et ses paramètres sont décodés dans votre type `P`, qui refuse les champs inconnus. Le tester avec `plugintest.RunDetector` ; voir [tier-ladder-detector](../../plugins/tier-ladder-detector/main.go).

Exécuter `go test -race ./...` puis `go vet ./...` depuis ce dossier et depuis celui de chaque plugin. Voir le [contrat du serveur](../../README.fr.md#protocole-des-exécutables).

Ce module suit la [licence MIT](LICENSE) de okx-mcp.
