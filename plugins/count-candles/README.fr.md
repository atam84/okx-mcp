# count-candles

[English](README.md) · **Français**

Exemple de plugin alimenté en données de marché publiques par le cœur. Il déclare [`data_requests`](../../README.fr.md#données-de-marché-pour-les-plugins) dans son manifeste, puis compte les instruments et les bougies confirmées reçus.

`{"instruments":["BTC-USDT"],"days":2}` renvoie par exemple `{"as_of":"…","days":2,"instruments":1,"unavailable":0,"candles":48,"series":[{"timeframe":"1h","candles":48,"missing":0,"fetched":48}]}`. `fetched` compte les bougies que le cœur a téléchargées chez OKX pour cet appel ; 0 signifie que le magasin de données local les avait déjà.

## Utilisation

Plugin Go autonome, protocole 1.0, compatible avec okx-mcp de `1.1.0-beta` inclus à `2.0.0` exclu. Voir [VERSION](VERSION) et [SKILL.md](SKILL.md). Il ne lit lui-même ni clé, ni compte, ni réseau. Le cœur collecte les bougies horaires dans son magasin local et sur les points d’accès publics d’OKX, puis les écrit dans le dossier privé du plugin.

Son entrée ne contient que les champs réservés : `instruments`, `top` (par défaut les 50 paires USDT actives les plus échangées), `days` (60 par défaut, 90 au plus), `as_of` et `offline`.

```sh
okx-mcp plugins help count-candles
okx-mcp plugins test count-candles
echo '{"top":50,"days":60}' | okx-mcp plugins run count-candles -input -
```

Via MCP local, appeler `run_plugin` avec `id` égal à `count-candles` et les champs réservés dans `data`. Un premier appel télécharge les bougies manquantes. Les suivants lisent le magasin et ne demandent que ce qui a clôturé depuis.

## Développement

Depuis la racine du dépôt avec Go 1.26, tester puis compiler dans un dossier temporaire sans installation persistante.

```sh
(cd plugins/count-candles && go test -race ./... && go vet ./...)
scripts/build-plugin.sh count-candles "$(mktemp -d)"
```

Ce module utilise la [licence MIT](LICENSE) d’okx-mcp.
