# okx-mcp

[![CI](https://github.com/atam84/okx-mcp/actions/workflows/ci.yml/badge.svg?branch=main)](https://github.com/atam84/okx-mcp/actions/workflows/ci.yml)
[![Sécurité](https://github.com/atam84/okx-mcp/actions/workflows/security.yml/badge.svg?branch=main)](https://github.com/atam84/okx-mcp/actions/workflows/security.yml)
[![Distribution](https://github.com/atam84/okx-mcp/actions/workflows/release.yml/badge.svg)](https://github.com/atam84/okx-mcp/actions/workflows/release.yml)
[![Go](https://img.shields.io/github/go-mod/go-version/atam84/okx-mcp?logo=go)](go.mod)
[![MIT](https://img.shields.io/badge/license-MIT-blue)](LICENSE)

[English](README.md) · **Français** · [Version des sources 1.4.1-beta](cmd/okx-mcp/VERSION) · Linux, macOS et Windows · [MIT](#licence)

**okx-mcp** est un serveur [MCP](https://modelcontextprotocol.io) local et un outil en ligne de commande écrits en Go. Il donne accès aux données de marché OKX, aux soldes et aux positions du compte. Il permet aussi de rejouer des stratégies Spot, de produire des rapports locaux et d’exécuter des analyses fournies par des plugins indépendants.

Par défaut, le serveur démarre en **lecture seule (RO)**. Les ordres et les modifications du levier nécessitent des options et des permissions supplémentaires. Les simulations restent fictives dans les deux modes.

[Premier essai](#premier-essai-sans-clé) · [Installation](#installation) · [Configuration](#emplacements-de-configuration) · [Commandes](#commandes) · [Connexion MCP](#connexion-mcp) · [Outils MCP](#outils-mcp) · [Sécurité](#sécurité-et-confidentialité)

[Modes RO et RW](#modes-ro-et-rw) · [Architecture](#architecture-de-lapplication) · [Plugins](#plugins-locaux) · [Créer un plugin](#créer-un-plugin-go) · [Créer un skill](#créer-un-skill) · [Compilation](#compiler-la-distribution) · [Suivi](SUIVI_DEV.md)

[Configuration JSON](#configuration-json) · [Analyse des actualités](#analyse-des-actualités) · [Commandes des actualités](#commandes-des-actualités)

Pour les agents IA : [AI_README-eng.md](AI_README-eng.md), en anglais, résume en un seul document les fonctionnalités, les outils, les contrôles d’ordres et les plugins.

## Modes RO et RW

La lecture seule (RO, *read-only*) et la lecture-écriture (RW, *read-write*) décrivent les droits du serveur `serve` sur le compte OKX. Le serveur lit ces options au démarrage. Il faut le redémarrer après modification.

| Mode | Configuration de `serve` | Clé OKX | Capacités |
|---|---|---|---|
| RO sans clé | `-enable-trading=false` | Aucune | Marchés publics, simulations, analyses locales approuvées |
| RO avec compte | `-enable-trading=false` | Read seule | Accès précédent et consultation des soldes, ordres, positions et exécutions. Une clé Trade est refusée pour ces lectures privées. |
| RW | `-enable-trading=true` | Read + Trade pour écrire | Ajoute 9 outils d’ordres. Une clé Read seule reste limitée aux lectures. |
| RW avec levier | RW et `-max-leverage N` avec N positif | Read + Trade | Ajoute `set_leverage` pour les swaps linéaires isolés pris en charge. |

**Environnement et permissions sont indépendants.** `-demo` sélectionne le compte de démonstration et ses clés. Sans démo, les écritures RW peuvent affecter les fonds réels. `OKX_ENABLE_TRADING` et `OKX_DEMO` définissent les valeurs par défaut. Un argument explicite l’emporte. Exemples de lancement pour un client stdio, avec RW limité ici à la démonstration.

```sh
okx-mcp serve -enable-trading=false
okx-mcp serve -demo=true -enable-trading=true
```

Les [contrôles de clé](internal/okx/permissions.go) refusent Withdraw et toute permission inconnue. Le serveur revérifie la clé avant chaque écriture. L’utilisateur doit confirmer l’opération précise dans son client. Les [limites et plans de risque](#plan-obligatoire-avant-une-entrée) s’appliquent aux nouvelles expositions. Un résultat de plugin ne vaut jamais autorisation.

**RO concerne le compte OKX.** Des commandes peuvent écrire des fichiers locaux et un plugin approuvé s’exécute avec les droits système de l’utilisateur. Le serveur mobile possède son propre registre de quatre outils publics.

## Architecture de l’application

Un seul binaire, quatre façons de le lancer. Toutes partagent les mêmes fichiers locaux.

```mermaid
flowchart TD
    Client["Client MCP"] -->|stdio| Serve
    Terminal["Terminal"] --> CLI
    Keys["Trousseau du système"] -.->|clé API| Serve
    Keys -.->|clé API| CLI
    Phone["Client privé"] -->|HTTPS| Mobile["okx-mcp mobile<br/>4 outils publics"]

    subgraph Run["okx-mcp"]
        Serve["serve<br/>outils MCP"]
        CLI["commandes"]
        Daemon["daemon<br/>collecte et veille, sans clé"]
    end
    subgraph DB["SQLite"]
        Store[("live.db / demo.db<br/>bougies, indicateurs, veille, journal, valeur")]
        News[("news.db<br/>titres, prix, déblocages")]
    end

    Run <--> DB
    Run --> API["Client OKX<br/>contrôles des permissions, des écritures et du risque"]
    Mobile -->|données publiques| API
    API <--> OKX(("OKX"))
    Run --> Manager["Gestionnaire de plugins"]
    DB -.->|données publiques seulement| Manager
    Manager <-->|JSON stdio| Plugin["Plugin approuvé"]
```

- [La CLI](cmd/okx-mcp/) lit les options, les [identifiants](internal/credentials/) et les chemins locaux. Le [serveur MCP](internal/mcpserver/) enregistre les outils selon le mode choisi. Le [démon](internal/daemon/), facultatif, tient à jour les données publiques et lance la [veille](internal/watch/) ; il ne charge aucune clé et ne peut envoyer aucun ordre.
- [Le client OKX](internal/okx/) limite les routes REST et signe les requêtes privées. [Le carnet](internal/orderbook/) traite les données publiques WebSocket. Les [simulations](internal/simulation/) utilisent des données fournies ou enregistrées, sans connexion.
- [Le gestionnaire](internal/pluginmanager/) découvre les paquets, vérifie leur compatibilité et les approbations, puis lance un processus par appel. Le [SDK Go](sdk/go/README.fr.md) gère les messages du protocole. Un plugin ne reçoit ni clé, ni base de données, ni donnée du compte.
- [Le catalogue intégré](internal/mcpserver/skills.json) conserve 13 noms pour `run_skill`. Les autres plugins sont accessibles via `run_plugin`. Les répertoires [skills/](skills/README.fr.md) et [strategies/](strategies/README.fr.md) contiennent les guides pour agents et les références. Le serveur analyse uniquement le répertoire configuré pour les plugins.

### Où sont les données

Deux bases SQLite contiennent les données. Les identifiants restent dans le trousseau du système ; les approbations, les poches et l’état du risque sont de petits fichiers du dossier de configuration.

| Fichier | Contenu | Écrit par |
|---|---|---|
| `data/live.db`, `data/demo.db` | Un [magasin de données](#magasin-de-données-local) par environnement : bougies, [indicateurs](#indicateurs-conservés), tickers, [liste de surveillance](#liste-de-surveillance-et-événements), et données privées du [journal d’ordres](#journal-dordres-et-résultats-par-stratégie) et de l’[historique de valeur](#valeur-et-argent-mis) | `serve`, `daemon`, CLI |
| `news/news.db` | [Titres d’actualité](#analyse-des-actualités), prix par minute et [calendrier des déblocages](#calendrier-des-déblocages-de-tokens) | commandes `news`, `daemon` |

```mermaid
flowchart LR
    subgraph W["Qui écrit"]
        D["daemon"]
        S["serve"]
        C["CLI"]
    end
    subgraph DB["live.db"]
        P["Données publiques de marché<br/>candles, indicators, tickers"]
        L["Liste de surveillance<br/>watch_entries, watch_events, watch_state…"]
        A["Données privées du compte<br/>journal_*, equity_*, cash_flows"]
    end
    D --> P
    D --> L
    S --> P
    S --> A
    S -->|"-enable-watch-write"| L
    C --> P & L & A
    P -->|market.json ou passage de veille| X["Plugins"]
    L -->|leur propre état seulement| X
```

Les tables du compte sont remplies par les requêtes signées de `serve` et de la CLI, jamais par le démon, et n’atteignent jamais un plugin. Pour interroger ces fichiers soi-même, voir [lire SQLite directement](#lire-sqlite-directement).

## Premier essai sans clé

Depuis la racine du dépôt, avec Go 1.26 ou supérieur et la chaîne de compilation indiquée dans [go.mod](go.mod).

```sh
go build -trimpath -o okx-mcp ./cmd/okx-mcp
./okx-mcp version
./okx-mcp help
./okx-mcp automate -input examples/automation/dca.json
```

La dernière commande simule deux achats fictifs de 25 USDT maximum. Elle affiche une ligne JSON par décision puis un bilan. Elle ne consulte ni le réseau ni le trousseau système. Sous Windows, choisir `okx-mcp.exe` en sortie de compilation.

| Besoin | Point de départ | Accès nécessaire |
|---|---|---|
| Observer le marché | [Scanner](#scanner-périodique-spot), [carnet](#carnet-spot-et-websocket), [bougies](#bougies-ohlcv-spot), [alertes](#alertes-de-prix-locales) | Données publiques ou relevés enregistrés selon la commande |
| Évaluer une stratégie | [Backtest](#rejeu-des-stratégies-spot), [courtier fictif](#courtier-fictif-et-journal-local), [DCA](#dca-automatisé-en-simulation), [grille](#grille-spot-en-simulation) | Aucune clé |
| Consulter son compte | [Configuration](#clé-de-compte), [archive](#archive-locale-des-exécutions), [capital](#courbe-du-capital-trading), [tableau de bord](#tableau-de-bord-web-local) | Clé de lecture pour les relevés, aucune clé pour relire les fichiers |
| Lancer une analyse locale | [Catalogue des 13 modules](#modules-locaux-via-mcp) | Plugins autonomes à approuver individuellement |
| Utiliser un téléphone | [Serveur privé](#accès-mobile-mcp-sur-réseau-privé) | Client HTTPS compatible, certificat et jeton dédié |

**Migration depuis 0.4.0.** Les clients qui utilisent les outils de trading optionnels doivent fournir un [plan](#plan-obligatoire-avant-une-entrée) pour toute nouvelle exposition. Un [contrôle de drawdown](#blocage-des-entrées-selon-le-drawdown) s’applique aussi. Les simulations restent indépendantes de ces outils.

## Analyse des actualités

Le [contrat des actualités](sdk/go/news/article.go) distingue événement, publication, réception et disponibilité en millisecondes Unix. Les simulations excluent toute information indisponible à la décision. Les textes externes restent des données non fiables.

SQLite utilise par défaut `~/.local/share/okx-mcp/news/news.db` sous Linux. Définir `OKX_NEWS_DB` avec un chemin absolu pour changer de base. Les corrections ajoutent une révision. La lecture seule ne crée aucun fichier.

Lister les flux publics autorisés avec `go run ./cmd/news-collector -sources`. Le collecteur autonome refuse les URL libres, les redirections et les réponses de plus de 4 Mio.

`go run ./cmd/news-collector -source okx -pages 2` lit les [annonces OKX](https://www.okx.com/docs-v5/en/) sans authentification. Choisir 1 à 20 pages. L’import historique devient visible à la collecte, sans antidater les données.

Utiliser `-source solana` pour les [incidents Solana](https://status.solana.com/history.rss) ou `-source fed` pour les [annonces de la Fed](https://www.federalreserve.gov/feeds/press_all.xml). `go run ./cmd/news-collector -calendar < events.json` lit un tableau JSON avec `title`, `url` HTTPS, `published` et `event` (RFC 3339). Les liens du calendrier ne sont pas ouverts.

Les titres identiques après normalisation sont regroupés sur 24 h à date d’événement égale. Plusieurs domaines ne prouvent pas une confirmation indépendante.

La [détection des actifs](sdk/go/news/assets.go) reconnaît plus de 100 symboles en majuscules et des noms de projets sans ambiguïté, en mots entiers : `TOP` ne correspond jamais à `OP`. Dans une paire comme `FIL/USDC` ou `BTC-USDT-SWAP`, seule la base est retenue, même inconnue. La devise de cotation ne compte que si le titre la cite ailleurs. Les symboles demandés avec `-asset`, `portfolio` ou `assets` en MCP sont aussi reconnus, y compris collés comme `PNUTUSDT`. Les mots qui sont aussi des sigles courants, comme `IP`, `ZK` ou `NOT`, ne sont reconnus que dans ces deux cas. Les autres actifs restent non attribués.

Les [règles de classification](sdk/go/news/classify.go) associent aux titres anglais les mots détectés. Négation, incertitude et signaux contradictoires neutralisent la tonalité. Ces indications ne sont pas des probabilités.

[news-impact-analyzer](plugins/news-impact-analyzer/README.fr.md) rapproche un article disponible de deux prix observés facultatifs. `REVIEW` indique un élément à examiner. Aucun ordre n’est émis.

`go run ./cmd/news-collector -prices ADA-USDT` collecte jusqu’à 100 clôtures confirmées d’une minute par paire, avec volumes et référence BTC-USDT. Utiliser `-before-ms` pour remonter le temps. Seules les clôtures simultanées sont rapprochées.

[news-event-backtester](plugins/news-event-backtester/README.fr.md) entre à la première clôture minute strictement postérieure à la disponibilité. Il refuse les minutes manquantes et les sorties futures. `cost_bps` regroupe frais, demi-spread et glissement estimé par côté. `volume_change` est une fraction.

Le champ facultatif `history` accepte 100 observations ordonnées sans chevauchement, avec `available_ms` et `points`. À frais et horizon identiques, le plugin calcule moyenne et médiane nettes, nombre de résultats positifs et excédent moyen. Le seuil de 30 observations est indicatif.

[news-market-strategy](plugins/news-market-strategy/README.fr.md) compare la conservation à une vente de 25 %, 50 % ou 100 % au prix courant. Le prix futur est une hypothèse fournie. La position restante est valorisée à ce prix sans liquidation.

Le filtrage utilise les symboles détenus et le sous-jacent des dérivés. Les résultats contiennent uniquement les données publiques. La recherche signale les résultats tronqués et examine au maximum 10 000 articles.

Pour comparer une rotation, renseigner `alternative` avec `asset`, `price` et `future`. La rotation achète l’autre actif dès la vente. Le rachat reprend l’actif initial au prix futur hypothétique. Chaque opération supporte les coûts indiqués.

`go run ./cmd/news-collector -source okx -watch 5m -count 3` émet les nouvelles observations en lignes JSON. Le premier passage inclut les importations historiques. Un compte nul poursuit la surveillance jusqu’à interruption. Une erreur de source arrête le suivi.

### Commandes des actualités

`sync`, `sync-prices` et `alerts` collectent les données publiques. Définir `news-db` dans la section JSON `common` ou passer `-news-db`. `-since-ms` et `-as-of-ms` portent sur la disponibilité, c’est-à-dire l’heure de réception locale. Après une première synchronisation, tout l’historique importé paraît donc récent. Utiliser `-published-since-ms` pour une fenêtre de publication, et `-published-before-ms` (borne exclue) avec le dernier `published_ms` pour remonter page par page. Les résultats commencent par les événements publiés le plus récemment, et `-limit` conserve ceux-là. `calendar` commence par l’échéance la plus proche. `portfolio` lit un instantané local du tableau de bord. `news impact`, `news backtest` et `news compare` prennent `-input FILE` via les plugins approuvés.

```sh
okx-mcp news sources
okx-mcp news sync -source okx -pages 2
okx-mcp news sync -source solana
okx-mcp news sync-prices -pair ADA-USDT
okx-mcp news prices -pair ADA-USDT
okx-mcp news latest -asset ADA,SOL
okx-mcp news history -asset SOL -limit 50
okx-mcp news history -asset SOL -published-since-ms 1764547200000
okx-mcp news search -query upgrade
okx-mcp news calendar
okx-mcp news portfolio -input examples/account.json
okx-mcp news alerts -source okx -watch 5m -count 2
okx-mcp news unlocks -asset STRK -days 14
```

MCP consulte la base locale avec `get_latest_news`, `get_asset_news`, `search_news`, `get_news_history`, `get_news_prices`, `get_portfolio_news` (fournir `assets`), `get_news_alerts` et `get_token_unlocks` ([calendrier des déblocages](#calendrier-des-déblocages-de-tokens)). Ils acceptent les mêmes bornes `published_since_ms` et `published_before_ms`. `since_ms` reste l’heure de disponibilité utilisée par `get_news_alerts`. `get_news_impact`, `backtest_news_event`, `get_event_statistics` et `compare_news_scenarios` exigent l’approbation du plugin correspondant. Passer l’objet d’entrée indiqué par `get_plugin_schema` dans `data`. Ces plugins sont aussi accessibles par `run_plugin`. Le catalogue historique de 13 skills reste distinct.

`okx-mcp news dashboard -out revue.html` crée un fichier HTML privé avec dates, mots détectés et liens externes. La page ne charge aucune ressource distante.

`scripts/ci/test-news.sh` rejoue un [incident SOL fictif](examples/news/sol-impact.json) et compare les [hypothèses](examples/news/sol-scenarios.json). Un plan fictif distinct vérifie exécution partielle, expiration, frais et rejeu. Aucune actualité ne déclenche d’ordre.

**Exemple de rejeu hors ligne.** Après installation et approbation des plugins concernés, utiliser les fichiers fictifs depuis la racine du dépôt. Pour rejouer un événement observé, renseigner `available_ms` avec la date de disponibilité de l’article, fournir à `points` les clôtures de `news prices` et fixer `as_of_ms` à la fin de la période étudiée. La fenêtre doit être complète. Un import effectué aujourd’hui ne permet pas de simuler une décision prise hier.

Les trois plugins d’actualités (news-impact-analyzer en `1.0.1-beta`, les deux autres en `1.0.0-beta`) disposent chacun d’un `SKILL.md` en anglais. Ils utilisent les titres, sans lire les articles complets. Un événement n’implique aucune causalité. Les résultats ne mesurent ni la fiabilité d’une source ni la probabilité de gain.

```sh
okx-mcp news impact -input examples/news/sol-impact.json
okx-mcp news backtest -input examples/news/event-window.json
okx-mcp news compare -input examples/news/sol-scenarios.json
```

### Calendrier des déblocages de tokens

okx-mcp ne télécharge aucun flux de déblocages, faute de source publique gratuite aux conditions d’utilisation claires. On importe plutôt un calendrier par source, en JSON ou en CSV, puis on le lit avec `okx-mcp news unlocks` ou l’outil `get_token_unlocks` :

```sh
okx-mcp news import-unlocks -file unlocks.csv -source tokenomist-2026-12
okx-mcp news unlocks -asset STRK,HYPE -days 14
```

- **CSV** : un en-tête avec `asset`, `time` (RFC 3339 ou `AAAA-MM-JJ`, en UTC), et `quantity` (nombre de tokens) ou `pct_circulating` (pourcentage de l’offre en circulation : `1.5` signifie 1,5 %). `category` et `source` sont facultatifs.
- **JSON** : `{"source":"…","covers_from":"…","covers_until":"…","unlocks":[{"asset":"STRK","time":"2027-01-15","quantity":127000000,"pct_circulating":3.1,"category":"team"}]}`.

Fonctionnement des imports et des lectures :

- Un fichier contient une seule source. Il couvre la période de son premier à son dernier événement, ou celle de `covers_from` et `covers_until`.
- Un nouvel import de la même source remplace les événements de cette source sur la période couverte.
- Une requête regarde d’un jour avant le début à `days` après. `checked` vaut vrai quand une source importée couvre toute la fenêtre. Sinon, une liste vide ne prouve rien.

Conflits et stockage :

- Un déblocage est marqué `conflict` quand une autre source suit le même actif, couvre cette date, et soit l’annonce avec plus de 5 % d’écart (à deux jours près), soit ne l’annonce pas. Les deux versions sont gardées et aucune n’est retenue en silence.
- Le premier import fait passer la base d’actualités au schéma 3, avec deux tables `unlocks` et `unlock_sources`. Avant cela, la collecte d’actualités garde le schéma 2. Un binaire antérieur à 1.1.0-beta refuse le schéma 3.
- Les plugins qui déclarent `unlocks` dans leurs [données demandées](#données-de-marché-pour-les-plugins) reçoivent les déblocages de leurs instruments et `unlocks_checked`.

## Configuration JSON

Utiliser `okx-mcp serve -config /chemin/absolu/okx.json` ou définir `OKX_CONFIG_FILE` avec un fichier de confiance. Aucun fichier n’est chargé implicitement. Placer l’option après la commande, l’action et l’identifiant éventuel. Priorité aux options explicites, puis aux variables d’environnement, à la section de la commande, à `common` et aux valeurs intégrées. Les chemins suivent les règles de la CLI. Garder les secrets dans le trousseau ou l’environnement. Activer le trading dans ce fichier a le même effet que l’option de la CLI.

```json
{"common":{"demo":true},"serve":{"enable-trading":false,"hide-amounts":true},"scan":{"pairs":"ADA-USDT,SOL-USDT","interval":"1m","count":1}}
```

Générer un [modèle de démonstration](examples/config/okx.json) dans un nouveau fichier et le vérifier hors ligne. `options` liste les clés et types acceptés. `validate` contrôle la structure, les noms et les types. Chaque commande vérifie les plages et les combinaisons de paramètres. Utiliser des chaînes pour les durées, prix et quantités. Le modèle active `dry-run` dans `plugins install`. Supprimer cette option ou passer `-dry-run=false` pour installer réellement.

```sh
okx-mcp config example > my-okx.json
okx-mcp config options
okx-mcp config validate -config my-okx.json
okx-mcp config paths -config my-okx.json -json
```

Le fichier généré contient `common` et les 31 sections de commandes et d’actions. Les valeurs vides de `config-dir`, `plugins-dir` et `news-db` gardent les emplacements par défaut du système. Pour les personnaliser, indiquer des chemins absolus. Dans `plugins install.from` uniquement, le préfixe littéral `${PWD}/` désigne le répertoire de lancement. `setup`, `status` et `forget` ciblent explicitement la démo. Adapter séparément ces trois valeurs si nécessaire.

Pour générer un tableau de bord hors ligne depuis la racine du dépôt, utiliser le modèle ci-dessus dans un espace de travail neuf. Les fichiers produits dans `state/` peuvent déjà exister lors d’un second essai. Choisir alors de nouveaux chemins de sortie. Le mode mobile nécessite ses propres fichiers TLS et un jeton privé.

```sh
mkdir -p -m 700 state
okx-mcp equity -config my-okx.json
okx-mcp alerts -config my-okx.json
okx-mcp dashboard -config my-okx.json
```

<a id="1-install"></a>
## Installation

**Pour installer cette révision, partir des sources.** Le fichier [VERSION](cmd/okx-mcp/VERSION) identifie le code du dépôt. Si aucune [release GitHub](https://github.com/atam84/okx-mcp/releases) ne correspond à la version voulue, il faut compiler le binaire localement. Le projet ne publie rien dans le registre GitHub Packages.

### Compiler depuis les sources

Choisir le binaire correspondant au système et au processeur. Les fichiers ci-dessous sont produits par le [script de compilation](#compiler-la-distribution).

| Système | x86-64 | ARM64 |
|---|---|---|
| Linux | `dist/linux-amd64/okx-mcp` | `dist/linux-arm64/okx-mcp` |
| macOS | `dist/darwin-amd64/okx-mcp` | `dist/darwin-arm64/okx-mcp` |
| Windows | `dist/windows-amd64/okx-mcp.exe` | `dist/windows-arm64/okx-mcp.exe` |

Sous Linux et macOS, [déployer depuis les sources](scripts/README.fr.md#déployer-okx-mcp-depuis-les-sources) avec Go et Bash. Le script compile uniquement pour la machine locale. Vérifier la destination avec la simulation avant de remplacer le binaire partagé.

```sh
scripts/deploy.sh --dry-run
scripts/deploy.sh
"$HOME/.local/bin/okx-mcp" --version
```

Indiquer le chemin absolu du binaire dans chaque client MCP puis redémarrer les clients concernés. Pour restaurer la sauvegarde, lancer `scripts/deploy.sh --rollback`. Les plugins s’installent [séparément](#plugins-locaux).

Le résultat attendu est `1.4.1-beta`. Les chemins `examples/…` de ce guide sont relatifs à la racine du dépôt. Le binaire autonome n’embarque pas ces fichiers.

Le plugin Claude Code reste en `1.0.0-beta`. Sa version et celles des plugins Go évoluent indépendamment du cœur.

### Installer une version publiée

Depuis l’archive extraite, `./install.sh --rollback` échange les liens gérés `current` et `previous`. `./uninstall.sh` retire ces liens et conserve les dossiers de versions et les réglages. Utiliser `--dry-run` et le même `--prefix` pour simuler ces opérations. Adapter le chemin des plugins du client après un changement de version.

Sous Linux ou macOS, lancer `./install.sh --all --dry-run` dans le dossier extrait et vérifié. Retirer `--dry-run` pour créer une installation isolée dans `~/.local/share/okx-mcp/portable` ou indiquer un nouveau répertoire absolu avec `--prefix`. Choisir `--core-only`, `--plugins-only` ou `--plugins count-samples,technical-analyst` pour une sélection. `--upgrade` crée une nouvelle installation avec la sélection demandée. Utiliser `current/bin/okx-mcp` pour le serveur et définir `OKX_PLUGINS_DIR` avec le chemin physique affiché suivi de `/plugins`. Examiner chaque plugin avant approbation. Le binaire partagé reste intact.

Après vérification de l’archive téléchargée, extraire son contenu puis vérifier `SHA256SUMS` dans `okx-mcp/` avec `sha256sum -c SHA256SUMS` ou `shasum -a 256 -c SHA256SUMS`. Le fichier `manifest.json` décrit le cœur, la plateforme, les versions, protocoles et empreintes des plugins. `docs/okx.json` est une configuration de démonstration.

La [liste de distribution](scripts/ci/release-files.sh) de la version 1.4.1-beta prévoit 16 fichiers. Six archives portables couvrent Linux, macOS et Windows sur amd64 et arm64. Quatre paquets Linux et quatre extensions MCPB installent le cœur. Les deux fichiers restants sont `SHA256SUMS` et `sbom.cdx.json`. La version 1.0.0-beta.1 conserve ses ZIP de plugins séparés.

Lorsqu’une version est disponible, choisir la [version GitHub](https://github.com/atam84/okx-mcp/releases) et le script d’installation de la même révision. Utiliser une archive `tar.gz` pour Linux ou macOS, un ZIP pour Windows ou un paquet Linux DEB ou RPM. Télécharger `SHA256SUMS` à côté du fichier et vérifier sa provenance. Les paquets natifs installent le binaire dans `/usr/bin`. Une copie dans `~/.local/bin` peut être prioritaire dans le `PATH`. Vérifier `command -v okx-mcp` avant de changer de méthode.

Pour une installation portable Linux amd64, définir `VERSION` avec le numéro publié sans le `v` initial. Depuis la racine du dépôt avec les fichiers téléchargés dans ce répertoire, exécuter les commandes suivantes.

```sh
gh attestation verify SHA256SUMS --repo atam84/okx-mcp &&
scripts/install.sh "okx-mcp-${VERSION}-linux-amd64.tar.gz" "$HOME/.local/bin"
"$HOME/.local/bin/okx-mcp" --version
```

Dans une archive portable, `okx-mcp/bin/` contient le serveur et `okx-mcp/plugins/` les paquets de cette plateforme. Le script vérifie la cible et le SHA-256, remplace uniquement le binaire et conserve la version précédente. Pour la restaurer, utiliser `scripts/install.sh --rollback "$HOME/.local/bin"`. Redémarrer le client MCP manuellement. Identifiants, modes et approbations des plugins restent inchangés. Sous Windows, comparer l’empreinte du ZIP à la liste vérifiée avec `Get-FileHash` et sauvegarder l’exécutable avant remplacement.

<a id="commands"></a>
## Commandes

`okx-mcp help` affiche le sommaire. `okx-mcp help serve` et `okx-mcp serve --help` donnent les mêmes options et leurs valeurs par défaut. Pour une sous-commande, utiliser par exemple `okx-mcp help buckets set`. L’aide est en anglais.

| Commande après `okx-mcp` | Utilisation |
|---|---|
| `serve` | Serveur MCP local sur les entrées et sorties standard. Le client lance le processus. |
| `mobile` | Serveur HTTPS distinct, limité à quatre outils publics. |
| `books -instrument BTC-USDT -updates 0` | Un instantané public. Utiliser `-record` ou `-replay` pour enregistrer ou relire un flux. |
| `scan -pairs BTC-USDT,ETH-USDT -count 1` | Un passage du scanner. Les seuils de volume, taille et écart sont configurables. |
| `alerts -rules FILE -state FILE` | Notifications locales. Ajouter `-replay FILE` pour travailler hors ligne. |
| `backtest -input FILE` | Rejeu chronologique. Ajouter `-dashboard FILE` pour un rapport HTML. |
| `backtest ladder -instrument OP-USDT` | Test d’une [échelle de paliers](#échelle-de-paliers-stratégie-t) sur les bougies publiques. |
| `paper -journal DIR` | Relire le journal fictif. Ajouter `-input FILE` pour y inscrire des événements. |
| `automate -input FILE` | Simuler un DCA, une grille ou une stratégie. `-watch` avec `-count` utilise des cotations publiques. |
| `plugins list` | [Inventaire local](#plugins-locaux) avec langage, version, compatibilité et état. |
| `config paths` | Afficher le binaire, les fichiers locaux, les caches, le nom de l’entrée du trousseau et les chemins habituels des clients. |
| `setup`, `status`, `forget` | Enregistrer, vérifier ou supprimer une clé locale. `-demo` sélectionne l’environnement de démonstration. |
| `snapshot [-demo]` | Exporter les soldes Trading en JSON et CSV dans `./private-exports` ou le dossier `-out`. |
| `buckets show`, `buckets set` | Consulter ou modifier les poches locales. Les deux acceptent `-file PATH`. |
| `archive -file FILE` | Synchroniser les exécutions d’un marché. `-show` relit le fichier sans clé. |
| `journal [show\|sync\|pnl\|label]` | Lire le [journal d’ordres](#journal-dordres-et-résultats-par-stratégie) et les résultats par stratégie, ou y étiqueter des ordres passés |
| `value [report\|record\|flows\|import]` | Suivre la [valeur du compte face à l’argent mis](#valeur-et-argent-mis), par jour ou par mois. Chaque action lit le compte avec la clé API enregistrée (Read suffit), `import` compris ; seul `report -offline` s’en passe |
| `reconcile [-file FILE] [-fix-journal]` | [Comparer](#rapprochement-des-ordres-ouverts) les ordres ouverts attendus avec OKX ; se termine en erreur au moindre écart |
| `daemon [run\|status]` | Tenir à jour les bougies publiques, leurs indicateurs, les tickers et les actualités, et lancer la liste de surveillance. Voir [démon de collecte](#démon-de-collecte). |
| `data [stats\|verify\|import\|backfill\|export\|prune\|vacuum]` | Entretenir le [magasin de données local](#magasin-de-données-local) |
| `indicators [show\|update\|rebuild\|export]` | Lire ou calculer les [indicateurs](#indicateurs-conservés) des bougies du magasin |
| `watch [list\|add\|remove\|pause\|resume\|ack\|events\|changes\|once\|wait\|serve\|add-from-scan]` | Tenir une [liste de surveillance](#liste-de-surveillance-et-événements) et enregistrer des événements sans clé. `once` et `wait` sortent avec le code 3 si un événement action est apparu, `wait` avec le code 4 si la veille est aveugle. |
| `equity -file FILE` | Lire la série de capital. `-record` ajoute un relevé, `-input` importe des données et `-svg` trace la courbe. |
| `dashboard -out FILE` | Générer un rapport HTML depuis `-input FILE` ou `-account`. |
| `help env`, `version` | Afficher les variables reconnues ou la version du binaire. |

## Emplacements de configuration

```sh
okx-mcp config paths
okx-mcp --config-paths -json
okx-mcp config paths -demo
```

Ces commandes fonctionnent sans réseau. Elles calculent les chemins sans créer de fichiers, ouvrir le trousseau ni analyser les réglages de Claude Code ou de Codex. Un chemin affiché peut donc désigner un fichier qui n’existe pas encore. Les chemins des clients sont indicatifs.

| Élément | Emplacement habituel sous Linux |
|---|---|
| Binaire commun aux deux clients | `~/.local/bin/okx-mcp` si installé comme indiqué plus haut |
| Déclaration du serveur dans Codex | `~/.codex/config.toml` ou `$CODEX_HOME/config.toml` |
| Déclaration Claude Code par projet | `~/.claude.json`, dans l’entrée du projet |
| Autorisations des plugins | `~/.config/okx-mcp/plugins.json` |
| Plugins locaux | `~/.local/share/okx-mcp/plugins/` ou `$XDG_DATA_HOME/okx-mcp/plugins/` |
| Poches du portefeuille | `~/.config/okx-mcp/buckets.json` |
| Sommets de capital et refus | `~/.config/okx-mcp/risk/` |
| Magasin de données local | `~/.local/share/okx-mcp/data/live.db` et `demo.db` (`-data-dir`, `OKX_DATA_DIR`) : bougies, instantanés de tickers, journal d’ordres et historique de valeur, voir [Magasin de données local](#magasin-de-données-local) |
| Caches publics | `~/.cache/okx-mcp/books/`, séparé en `live` et `demo` ; `~/.cache/okx-mcp/candles/` est le cache de bougies des versions précédentes, importé dans le magasin |
| Identifiants | Trousseau système, service `okx-mcp`, entrée `live` ou `demo`, sauf identifiants fournis par l’environnement |

Pour choisir un autre dossier, passer `-config-dir` avec un chemin absolu à `config paths`, `plugins`, `serve`, `buckets show` ou `buckets set`. Cette option prime sur `OKX_CONFIG_DIR`, puis sur le dossier de configuration système. Pour les poches, `-file` sur les commandes `buckets` et ensuite `OKX_BUCKETS_FILE` sont prioritaires sur le chemin dérivé du dossier.

```sh
okx-mcp config paths -config-dir "$HOME/.config/okx-mcp"
okx-mcp buckets show -config-dir "$HOME/.config/okx-mcp"
```

Le choix du dossier ne déplace ni les fichiers existants, ni les clés, ni les caches publics. **Avant de changer de dossier sur un compte déjà suivi, conserver et transférer tout le sous-dossier `risk`**. Un dossier vide démarre un nouveau suivi du sommet de capital. Utiliser le même dossier sur les deux clients pour conserver cette référence commune. Le programme ne charge pas de fichier global `config.yaml`.

### Partager le même binaire

Dans chaque client, indiquer le même chemin absolu pour `command`, par exemple `/home/utilisateur/.local/bin/okx-mcp`. Remplacer `utilisateur` par le nom du compte local. Les arguments de lancement restent propres à chaque client. Une configuration Codex en lecture seule peut donc coexister avec une configuration Claude Code différente. Les processus déjà lancés continuent à utiliser leur ancienne version jusqu’au redémarrage du serveur MCP.

```toml
[mcp_servers.okx]
command = "/home/utilisateur/.local/bin/okx-mcp"
args = ["serve", "-enable-trading=false"]
```

Une clé avec permission Trade peut réussir `okx-mcp status` et être refusée pour les lectures privées dans un serveur MCP en lecture seule. Utiliser une clé **Read** sans Trade pour ce serveur. Ne pas remplacer la clé partagée si un autre client en dépend.

<a id="2-create-an-api-key"></a>
## Clé de compte

Les données publiques et simulations fonctionnent sans identifiants. Pour les opérations de lecture privées, créer une clé API OKX V5 avec la permission **Read**. Conserver sa phrase secrète et limiter les adresses IP autorisées si possible. Utiliser des identifiants distincts pour la démonstration et le compte réel.

```sh
okx-mcp setup -demo
okx-mcp status -demo
```

La saisie interactive masque les secrets. `setup` vérifie les permissions avant l’enregistrement dans le trousseau du système. Enlever `-demo` pour le compte réel si `OKX_DEMO` est désactivé. `forget -demo` supprime la clé de démonstration du trousseau local. Cela ne révoque pas la clé chez OKX.

OKX supprime une clé avec la permission Trade et sans liste d’IP après 14 jours sans utilisation, sans indiquer la date du dernier usage. okx-mcp enregistre donc chaque requête signée réussie dans `keys/` sous le dossier de configuration, dans un fichier nommé d’après une empreinte de l’environnement et de la clé. `status` et `check_key_permissions` affichent l’usage enregistré avant le contrôle en cours et, pour une telle clé, l’expiration estimée avec `key-expiry-soon` dès trois jours avant. Les appels d’autres programmes ne sont pas comptés : l’estimation pèche par avance. `okx-mcp status -offline` lit seulement cet enregistrement, suppose une clé Trade sans liste d’IP et se termine en erreur en cas d’alerte, ce qui convient à un contrôle quotidien planifié. Utiliser le même `-config-dir` que `serve`.

Le stockage utilise Windows Credential Manager, le trousseau macOS ou Secret Service sous Linux. En l’absence de trousseau, voir les [variables d’environnement](#variables-denvironnement).

<a id="3-connect-an-ai-client"></a>
## Connexion MCP

Le serveur `serve` utilise le transport stdio. Le client l’exécute localement. Une session lancée seule dans un terminal attend les messages MCP. Pour une consultation en lecture seule, laisser `OKX_ENABLE_TRADING` désactivé.

### Claude Code

```sh
claude mcp add --scope user --transport stdio okx -- okx-mcp serve -enable-trading=false
```

Le [plugin Claude Code](packaging/claude-code-plugin/) utilise également `okx-mcp serve` et suppose que le binaire est dans le `PATH`. Depuis la racine du dépôt, l’installation via le catalogue local se fait avec les commandes suivantes.

```sh
claude plugin marketplace add .
claude plugin install okx@okx-mcp-marketplace
```

### Claude Desktop

Ouvrir le fichier `.mcpb` de son système et de son architecture, par exemple `dist/okx-mcp-1.4.1-beta-windows-amd64.mcpb`. Les quatre extensions Windows et macOS incluent le serveur. Le formulaire de l’extension demande les trois identifiants OKX et propose le mode démo, le trading optionnel, le plafond par ordre et le masquage des montants. Les extensions contiennent le cœur seul. Les plugins doivent être installés et approuvés séparément sur la machine. La configuration fournie ne lance pas de serveur mobile.

### Codex CLI

Dans `~/.codex/config.toml`, utiliser la configuration suivante.

```toml
[mcp_servers.okx]
command = "okx-mcp"
args = ["serve", "-enable-trading=false"]
```

### Autres clients stdio

```json
{ "mcpServers": { "okx": { "command": "okx-mcp", "args": ["serve", "-enable-trading=false"] } } }
```

### Réel et démo en parallèle

Pour essayer une stratégie pendant quelques semaines sans argent réel, enregistrer un second serveur sur le compte démo à côté du serveur réel. Enregistrer d’abord une clé démo distincte avec `okx-mcp setup -demo`. Chaque processus ne lit que la clé de son environnement, et le client préfixe les outils par le nom du serveur : `okx` et `okx-demo` restent distincts. Indiquer `-demo` explicitement sur les deux pour que `OKX_DEMO` ne bascule pas l’entrée réelle.

```sh
claude mcp add --scope user --transport stdio okx -- okx-mcp serve -demo=false -enable-trading=false
claude mcp add --scope user --transport stdio okx-demo -- okx-mcp serve -demo=true -enable-trading=true -max-order-usdt 100
```

Les autres clients peuvent partir de [`examples/clients/live-and-demo.json`](examples/clients/live-and-demo.json). Les caches de bougies et de carnets, les sommets de drawdown et les entrées du trousseau sont déjà séparés entre démo et réel. Les deux serveurs partagent la répartition en poches, le journal des refus (chaque ligne indique `demo`) et les approbations de plugins. Pour séparer aussi les poches, donner au serveur démo son propre `-config-dir`, puis y approuver ses plugins.

Pour un client distant compatible avec un jeton Bearer et un réseau privé, consulter [l’accès mobile](#accès-mobile-mcp-sur-réseau-privé).

<a id="security-model"></a>
## Sécurité et confidentialité

- **Permissions.** Le serveur vérifie `GET /api/v5/account/config`. Il refuse toute clé avec **Withdraw** ou une permission inconnue. En lecture seule, il refuse aussi **Trade**. Une vérification positive est conservée dix minutes pour les lectures. Chaque demande de modification vérifie à nouveau la clé.
- **Accès au compte.** `archive`, `equity -record` et `dashboard -account` exigent une clé de lecture seule. `status`, `snapshot` et la saisie des positions initiales dans `buckets set` acceptent aussi une clé Trade, avec un client incapable d’envoyer des ordres.
- **Réseau.** Le client REST limite les appels à 31 combinaisons de méthodes et chemins sur `openapi.okx.com`, dont 23 lectures, 7 écritures liées aux ordres et un réglage du levier. Les historiques de dépôts et de retraits ne sont lus que pour l’[historique de valeur](#valeur-et-argent-mis) : seuls la monnaie, le montant, la date et l’état sont décodés. Il ignore les proxys et refuse les redirections. Le carnet utilise uniquement le canal public `books` de `ws.okx.com` ou `wspap.okx.com` en démo, sans clé.
- **Limites du compte.** Aucun transfert, retrait, achat ou rachat Earn, changement de mode de compte ou de position, ni gestion de sous-compte. Les permissions ne remplacent pas l’examen de chaque demande par l’utilisateur.
- **Confidentialité.** Le client IA peut transmettre les résultats à son fournisseur de modèle. `serve -hide-amounts` masque les montants dans les rapports de compte et conserve prix et pourcentages. Les confirmations d’ordres et les données fournies aux simulations peuvent encore contenir des quantités. Garder les exports, journaux et rapports HTML privés.
- **Données.** La valorisation utilise un cache d’instruments d’une heure et de prix de 15 secondes. Le scanner utilise des listes fraîches. Les lectures paginées sont espacées. Une limitation de débit déclenche une pause.

<a id="tools"></a>
## Outils MCP

Le serveur local enregistre **55 outils hors trading**, dont certains exigent une clé ou un plugin approuvé. Les **9 outils de trading** et le **réglage du levier** sont optionnels. `-enable-watch-write` ajoute quatre outils qui ne modifient que la [liste de surveillance](#liste-de-surveillance-et-événements) locale. Le serveur mobile a son propre registre de quatre outils publics.

### Compte et portefeuille

| Outil | Résultat |
|---|---|
| `get_portfolio` | Avoirs Trading, Funding et Simple Earn Flexible regroupés par actif, valeur en USDT et répartition. |
| `get_trading_balances` | Solde disponible, fonds bloqués, capitaux propres et coût moyen Spot par devise. |
| `get_funding_balances` | Soldes Funding et valorisation en USDT. |
| `get_open_orders` | Ordres ouverts ordinaires et algorithmiques, reste à exécuter et distance au marché. |
| `get_positions` | Positions, marge, liquidation, résultat latent et ordres liés. |
| `get_trade_history` | Exécutions récentes et synthèse par instrument ou marché. |
| `get_order` | État d’un ordre à partir de son identifiant. |
| [`get_leverage`](#levier-isolé-des-perpétuels) | Levier isolé et limites du contrat. |
| [`get_fee_rates`](#frais-du-compte) | Frais maker et taker du compte pour une paire Spot ou un perpétuel linéaire, en points de base. |
| `check_key_permissions` | Permissions, acceptation de la clé et modes du compte. |
| [`get_buckets`](#poches-du-portefeuille) | Poches de long terme et de trading, actifs non affectés et résultat hebdomadaire. |
| [`get_order_journal`, `get_strategy_pnl`](#journal-dordres-et-résultats-par-stratégie) | Journal d’ordres avec étiquettes, raisons, liens et exécutions, et résultats par stratégie. |
| [`reconcile_orders`](#rapprochement-des-ordres-ouverts) | Ordres ouverts manquants, inattendus ou différents, et exécutions absentes du journal. |
| [`get_equity_report`](#valeur-et-argent-mis) | Valeur, argent mis, résultat, part marché et part trading, par jour ou par mois. |
| [`watch_list`, `get_watch_events`](#liste-de-surveillance-et-événements) | La liste de surveillance et les événements de ses passages, après un curseur. Sans clé. |
| `watch_add`, `watch_remove`, `watch_pause`, `ack_watch_event` | Seulement avec `-enable-watch-write` : modifier la liste de surveillance locale ou acquitter des événements. Chaque modification est journalisée. |

Les estimations utilisent les derniers prix Spot, jusqu’à trois conversions et des calculs rationnels. Aucun stablecoin n’est supposé égal à 1 USDT. Les capitaux propres Trading incluent le résultat latent des dérivés concernés. Les dettes diminuent la valeur. Les actifs sans cours figurent dans `unpriced_assets` et sont exclus du total. Vérifier `partial_valuation` et les avertissements, notamment si Simple Earn Flexible est indisponible. Le total exclut les autres produits Earn, le staking, les produits structurés, les robots, le copy trading et les sous-comptes.

`get_trade_history` consulte les trois derniers mois, jusqu’à 1 000 exécutions par appel. La liste affiche 100 lignes par défaut, 500 au maximum. La synthèse utilise toutes les lignes récupérées. Si `incomplete` est vrai, réduire la période ou sélectionner un instrument. L’[archive locale](#archive-locale-des-exécutions) permet de conserver un historique plus long.

### Marchés publics

| Outil | Résultat |
|---|---|
| `get_asset_price` | Cours d’un actif en USDT et chemin de conversion. |
| `get_instrument` | Pas de cotation, lot, taille minimale, contrat, levier maximal et cours. |
| [`get_funding_rate`](#taux-de-financement-des-perpétuels) | Financement prévu, échéances et taux réalisés. |
| [`get_open_interest`](#intérêt-ouvert-des-contrats) | Intérêt ouvert et évolution historique. |
| [`get_order_book`](#carnet-spot-et-websocket) | Jusqu’à 400 niveaux par côté et rejeu hors ligne. |
| [`analyze_order_book`](#profondeur-et-glissement) | Profondeur, prix moyen, glissement et écart. |
| [`get_candles`](#bougies-ohlcv-spot) | Bougies Spot clôturées, périodes de 1 min, 5 min, 1 h, 4 h et 1 jour UTC. |
| [`analyze_spot_regime`](#régime-de-marché-spot) | Régime du marché et contexte BTC. |
| [`get_spot_movers`](#hausses-et-baisses-spot) | Classement des hausses et baisses sur 24 h. |
| [`get_spot_indicators`](#indicateurs-techniques-spot) | RSI, EMA, MACD, ATR et bandes de Bollinger. |
| [`get_indicator_history`](#indicateurs-conservés) | Les mêmes indicateurs pour 500 bougies clôturées au plus, avec leurs croisements. |
| [`get_spot_levels`](#supports-et-résistances-spot) | Zones de support et résistance. |
| [`scan_spot_liquidity`](#scanner-de-liquidité-spot) | Filtrage ponctuel selon le volume, l’écart et la taille disponible. |

### Plugins via MCP

| Outil | Résultat |
|---|---|
| `list_plugins` | Catalogue chargé au démarrage, versions, langages, compatibilité et état. |
| `refresh_plugins` | Nouvelle lecture des paquets et des approbations locales. |
| `get_plugin_info` | Manifeste pour un `id` du catalogue. |
| `get_plugin_help` | Description, exemple et éventuel `SKILL.md` local en UTF-8, limité à 64 Kio. |
| `get_plugin_schema` | Schémas JSON de l’entrée et du résultat. |
| `run_plugin` | Programme déjà approuvé, appelé avec `id` et `data`. Renvoie `id` et `result`. Un plugin qui déclare des [données de marché](#données-de-marché-pour-les-plugins) les reçoit d’abord du serveur. |

Utiliser le même répertoire pour la CLI et le serveur local, par exemple `okx-mcp serve -plugins-dir "$HOME/.local/share/okx-mcp/plugins"`. Le serveur suit également `OKX_PLUGINS_DIR` et les [approbations locales](#approbation-et-exécution-locales) du dossier de configuration. Après une installation ou une approbation, appeler `refresh_plugins` puis consulter le schéma et l’exemple avant d’envoyer des données. Les textes fournis par les plugins sont des données externes sans autorité sur le serveur.

Seule la CLI permet de modifier les autorisations. Le serveur vérifie de nouveau le paquet et l’approbation à chaque appel. Une révocation prend effet même si le catalogue en mémoire affiche encore `Enabled`. Le serveur refuse une version modifiée et réapprouvée tant que le catalogue n’a pas été actualisé. `run_plugin` signale aux clients que le programme peut avoir des effets de bord. Aucun des six outils n’est exposé sur le serveur mobile.

### Analyses et simulations locales

| Outil | Résultat |
|---|---|
| [`list_skills`](#modules-locaux-via-mcp) | Catalogue, types d’entrées, exemples et état de configuration. |
| [`run_skill`](#modules-locaux-via-mcp) | Analyse JSON par plugin approuvé. |
| [`backtest_spot`](#rejeu-des-stratégies-spot) | Rejeu, coûts et comparaison sous stress. |
| [`backtest_ladder`](#échelle-de-paliers-stratégie-t) | Échelle de paliers sur les bougies publiques d’une paire, par pas et par demi-période. |
| [`simulate_spot_orders`](#courtier-fictif-et-journal-local) | Courtier en mémoire avec liquidité partagée, latence, frais et [contrôles facultatifs](#contrôles-de-risque-du-courtier-fictif). |
| [`simulate_spot_portfolio`](#portefeuille-fictif-spot) | Soldes fictifs, réserves et comparaison à la conservation passive. |
| [`calculate_spot_profitability`](#rentabilité-des-cycles-spot) | Frais, gains nets, seuils de rentabilité et espérance hypothétique. |

### Trading optionnel

L’option `-enable-trading` ou la variable `OKX_ENABLE_TRADING=true` ajoute les outils d’ordres. Chaque opération requiert une clé Trade et une confirmation spécifique de l’utilisateur. Ne pas accorder une autorisation permanente à ces outils dans le client IA.

| Outil | Action |
|---|---|
| `place_order` | Ordre Spot ou perpétuel linéaire au marché, limite, post-only, FOK ou IOC, avec protections facultatives. |
| `amend_order` | Modifier le prix ou la quantité totale, exécutions déjà réalisées comprises. |
| `cancel_order` | Annuler un ordre ordinaire. |
| [`place_trailing_stop`](#stops-suiveurs) | Protéger un avoir Spot au comptant ou réduire une position. |
| [`place_trigger_order`](#ordres-à-déclenchement-indépendants) | Créer un ordre conditionnel indépendant. |
| [`place_batch_orders`](#ordres-groupés) | Valider 1 à 20 ordres puis contrôler chaque réponse du lot. |
| `place_tp_sl` | Protéger une position ou un avoir Spot au comptant sans emprunt. |
| `cancel_algo_order` | Annuler un ordre algorithmique. |
| `close_position` | Clôturer entièrement une position sur perpétuel ou future à échéance. |
| [`set_leverage`](#levier-isolé-des-perpétuels) | Régler le levier isolé avec un plafond `-max-leverage` positif et une confirmation distincte. |

Les tailles sont en devise de base pour le Spot ou en contrats pour les swaps. Pour un achat Spot au marché, `size_unit: quote` indique le montant à dépenser. Le serveur vérifie le lot, la taille minimale, le pas de prix et le sens des protections. Aucun nouvel ordre sur contrat inverse, future à échéance, option ou instrument MARGIN. Les swaps utilisent la marge croisée par défaut. Le mode Spot du compte ne permet pas de négocier des swaps. Un ordre Spot utilise `cash` en modes Spot et Futures, `cross` en modes multidevise et portefeuille, avec possibilité d’emprunt automatique selon le compte.

Le plafond `-max-order-usdt` de 1 000 USDT par défaut s’applique à tous les ordres Spot et aux ordres sur perpétuels pouvant augmenter l’exposition. Les réductions garanties sur dérivés et les clôtures en sont exemptées. Toute nouvelle exposition doit aussi satisfaire le [plan de risque](#plan-obligatoire-avant-une-entrée) et le [contrôle de drawdown](#blocage-des-entrées-selon-le-drawdown).

Chaque appel envoie au plus une requête de modification, sans relance automatique. En cas de réponse incertaine, vérifier l’état de l’ordre avec `get_order` ou `get_open_orders`. Pour un lot, rapprocher chaque identifiant client séparément. Ne jamais renvoyer un lot complet à la suite d’un rejet partiel.

### Journal d’ordres et résultats par stratégie

Chaque outil d’ordre accepte une étiquette facultative `tag`, par exemple `T-ARB-4`, `F-SOL-12` ou `G-ETH` : lettres, chiffres, `-`, `_` ou `.`, 48 caractères au plus. La stratégie est la partie qui précède le premier `-`. L’étiquette complète est conservée dans le journal d’ordres local, qui fait référence. OKX n’en reçoit que les lettres et les chiffres, limités à 16 (`T-ARB-4` devient `TARB4`) : c’est un simple repère visible dans l’app OKX. Le journal est rangé dans le [magasin de données local](#magasin-de-données-local) de l’environnement, sous la même empreinte de compte que `risk/`. Il n’est jamais purgé.

Avant d’envoyer un ordre, le serveur inscrit son intention dans le journal : identifiant client, étiquette, `plan` et sa raison, lien `closes`, taille et prix. Il note ensuite la réponse d’OKX, les modifications et les annulations. Si le journal ne peut pas être écrit (disque plein, magasin occupé ou illisible) :
- un ordre qui ouvre ou augmente une position est refusé, avec la raison `journal` dans `risk/refusals.jsonl` ;
- en Spot, tout achat ouvre ou augmente une position et attend donc le journal, y compris un rachat qui cite une vente dans `closes` et un stop d’achat ;
- une réduction (stop en réduction seule compris), un TP/SL de `place_tp_sl`, une vente Spot au comptant (stop de vente compris), `close_position` ou une annulation passe quand même. L’échec est signalé dans le résultat et dans `risk/journal-errors.jsonl`, et la synchronisation suivante relit l’ordre sur OKX.

Un TP/SL attaché à un ordre reçoit un identifiant client dérivé de celui de l’ordre : ses exécutions héritent ainsi de l’étiquette de l’ordre. Un ordre créé par un ordre conditionnel ou algorithmique hérite de l’étiquette de ce dernier.

`get_order_journal` et `get_strategy_pnl` synchronisent d’abord le journal avec OKX, par des requêtes signées en lecture seule : ordres ouverts, ordres algorithmiques ouverts, ordres terminés des trois derniers mois (`orders-history-archive`), exécutions, et registre `closes` de `risk/closes/`. Avec `offline`, ils lisent le journal tel quel. `get_order_journal` filtre par étiquette (`T-ARB-*` pour un préfixe), stratégie, instrument, état et période. Avec `detail`, il ajoute les événements et les exécutions de chaque ordre. Un ordre algorithmique qui n’est plus en attente devient `triggered` si un ordre le cite, sinon `ended` : l’historique d’OKX ne dit pas s’il a été annulé ou s’il a expiré. Un TP/SL ou un OCO montre ses deux branches, `take_profit_trigger` et `stop_loss_trigger` avec leurs prix d’ordre (`-1` : ordre au marché), de même qu’un ordre ordinaire avec un TP/SL attaché. `trigger_price` reprend le déclencheur du stop. Un ordre inscrit avant 1.2.0-beta reçoit sa prise de profit à la synchronisation suivante, tant qu’il est en attente.

`get_strategy_pnl` fait les comptes par stratégie :
- **Aller-retour qui vend d’abord :** un achat dont `closes` cite une vente forme avec elle un aller-retour, calculé comme dans `tiers.py` d’okx-trading. Les coins gagnés sont la quantité reçue après les frais en coin, moins la quantité vendue. Ils sont valorisés au prix de rachat, et l’on ajoute ce qui reste en devise de cotation du produit net de la vente. L’aller-retour compte dès que les achats ont reçu au moins la quantité vendue, ou dès qu’aucun de ses ordres de rachat n’est encore ouvert.
- **Autres exécutions Spot :** coût moyen, frais compris. **Swaps :** résultat de clôture fourni par OKX, moins les frais.
- **Résultat :** réalisé en USDT, frais, coins gagnés, allers-retours, et ce qui reste ouvert (stock au coût, ventes en attente de rachat, ordres ouverts et valeur des achats ouverts). Un gain est daté par son exécution de clôture.

OKX ne permet pas d’ajouter une étiquette à un ordre existant. `okx-mcp journal label -file labels.jsonl` étiquette des ordres passés dans le journal seulement, jamais sur OKX. Le fichier contient un objet JSON par ligne : `{"order_id":"…","tag":"T-ARB-4","closes":"<ID de la vente>","note":"…"}`. Une nouvelle étiquette remplace la précédente ; `tag` et `closes` vides la retirent. Elle s’applique dès qu’une synchronisation lit l’ordre.

Les autres sous-commandes :
- `journal sync` synchronise seulement ;
- `journal show` et `journal pnl` reprennent les deux outils, et `-offline` lit le journal sans clé. Avec `serve -hide-amounts`, ces outils et `reconcile_orders` retirent quantités, valeurs, frais et résultats, et gardent prix, états et étiquettes ;
- `data stats` compte les ordres, exécutions et étiquettes du journal.

### Budgets par stratégie

`serve -budgets FILE` applique aux achats Spot les budgets de l’utilisateur. Sans l’option, rien ne change. Le fichier est en JSON, une entrée par stratégie, c’est-à-dire le préfixe de l’étiquette avant son premier `-` ([exemple](examples/budgets/budgets.json)) :

```json
{
  "T-": {"allow_new_buys": false, "allow_follow_up_buys": true},
  "G-": {"max_open_usdt": "100"},
  "F-": {"max_open_usdt": "60", "max_new_usdt_per_day": "60"},
  "default": {"max_open_usdt": "50"}
}
```

- **Achats nouveaux et achats de suite.** Un achat qui cite une vente dans `closes` est un achat de suite : seul `allow_follow_up_buys` s’y applique, car la règle de `closes` le borne déjà au produit de la vente. Tout autre achat Spot est un nouvel achat : `allow_new_buys`, `max_open_usdt` et `max_new_usdt_per_day` s’appliquent. Les deux interrupteurs valent `true` par défaut.
- **Exposition ouverte.** `max_open_usdt` borne ce que la stratégie engage sur les paires en USDT, tel que le journal l’enregistre : le stock au coût moyen (celui de `get_strategy_pnl`), la partie non exécutée des nouveaux achats ouverts et les nouveaux stop-achats en attente, plus l’achat demandé.
- **Nouveaux achats du jour.** `max_new_usdt_per_day` borne les nouveaux achats passés dans les 24 dernières heures : ceux encore ouverts pour toute leur taille, les autres pour ce qui a été exécuté.
- **Budget par défaut.** `default` couvre les achats sans étiquette et les stratégies sans budget propre ; `untagged` peut avoir le sien. Sans `default`, ces achats n’ont pas de budget.
- **Outils concernés.** `place_order`, `place_trigger_order`, chaque achat de `place_batch_orders` (contrôlés ensemble) et un `amend_order` qui agrandit un achat Spot (pour ce qu’il ajoute, compté comme nouvel achat même sur un rachat, puisque l’agrandir exige un plan). Les ventes, réductions, annulations et swaps ne sont pas concernés, et les exemptions reduce-only et clôture du plafond par ordre restent les mêmes.

Le fichier est relu avant chaque achat Spot : une modification s’applique tout de suite. `serve` refuse de démarrer avec un fichier invalide, et un fichier devenu illisible refuse les achats Spot jusqu’à sa correction. Un contrôle et son achat tiennent un verrou, si bien que deux achats ne consomment jamais la même marge. Un refus n’envoie rien, commence par `strategy budget` et est consigné dans `risk/refusals.jsonl` avec le motif `strategy budget`. `get_strategy_pnl` liste chaque budget avec ses stratégies et son utilisation. Le journal est lu tel qu’enregistré : les exécutions depuis la dernière synchronisation comptent comme les ordres ouverts dont elles viennent, et un ordre passé hors de ce serveur compte dès qu’une synchronisation l’a lu.

### Rapprochement des ordres ouverts

`reconcile_orders` et `okx-mcp reconcile` comparent les ordres censés être ouverts avec les ordres ouverts sur OKX, ordinaires et algorithmiques. Par défaut, les ordres attendus sont les ordres ouverts du journal, tel qu’il est enregistré, sans synchronisation préalable. L’option `-file` de la CLI (tableau JSON ou un objet par ligne) et la liste `expected` de l’outil les remplacent, par exemple par les ordres que connaît le fichier d’état d’une stratégie. Chaque entrée donne `order_id` ou `client_order_id` et `instrument`, et peut ajouter `kind` (`order` ou `algo`), `side`, `price`, `trigger_price`, `take_profit_trigger` et `stop_loss_trigger` (ordres algorithmiques), `size`, `filled`, `state` et `tag`. Seuls les champs fournis sont comparés.

Le rapport donne :
- **missing** : les ordres attendus qu’OKX ne liste plus comme ouverts, avec leur état final lu chez OKX (`filled`, `canceled`), la quantité exécutée et le prix moyen. Pour un ordre algorithmique, l’état est `triggered` si un ordre le cite, sinon `not_pending` ;
- **unexpected** : les ordres ouverts absents de la liste attendue, avec l’état et l’étiquette du journal s’il les connaît ;
- **differences** : sens, prix, déclencheur, taille, quantité exécutée ou état. Le déclencheur d’un stop suiveur suit le marché et n’est pas comparé ;
- **opened_by_expected** : les ordres créés par un ordre attendu (TP/SL attaché, ordre passé au déclenchement). Ils ne comptent pas comme écarts ;
- **unjournaled_fills** : les exécutions OKX des 7 derniers jours (`fills_since`) que le journal n’a pas enregistrées, en indiquant s’il connaît leur ordre.

`in_sync` vaut vrai quand rien ne diffère et que chaque liste a été lue en entier. Sinon, la CLI se termine en erreur, ce qui convient à une vérification planifiée. Toutes les requêtes sont des GET signés, déjà utilisés par le journal. La comparaison ne modifie ni le compte ni le journal. Avec `fix_journal` (`-fix-journal`), le journal est ensuite synchronisé depuis OKX, et le résultat indique ce que la synchronisation a lu. Le fichier ou la liste ne sont jamais modifiés.

### Valeur et argent mis

`get_equity_report` et `okx-mcp value` suivent la valeur du compte face à l’argent mis, comme `track.py` dans okx-trading :
- **valeur** : Trading, Funding et Simple Earn Flexible aux derniers prix Spot, comme `get_portfolio` ;
- **argent mis** : la base de départ à ses propres prix, plus les dépôts moins les retraits, chacun à sa valeur en USDT à l’arrivée ;
- **référence** (`hold`) : les avoirs de départ et chaque dépôt gardés tels quels (un dépôt de coin reste ce coin), aux prix de la période ;
- **résultat** = valeur − argent mis = part **marché** (référence − argent mis : ce qu’aurait rapporté le fait de garder) + part **trading** (valeur − référence).

Chaque ligne clôt un jour UTC ou un mois sur son dernier instantané, avec les variations depuis la ligne précédente. Sauf `offline`, un appel prend un instantané (au plus un toutes les 5 minutes). Il lit aussi les historiques de dépôts et de retraits depuis la base de départ, par deux GET signés : `asset/deposit-history` et `asset/withdrawal-history`. Seuls la monnaie, le montant, la date et l’état sont conservés, sous une empreinte de l’identifiant OKX, jamais les adresses ni les identifiants de transaction. Un dépôt de coin est valorisé à la clôture de sa bougie d’une minute. Un retrait compte ses frais de réseau. Instantanés, flux et base de départ sont rangés dans le [magasin de données local](#magasin-de-données-local) et ne sont jamais purgés.

Les flux détectés ne comptent pas d’eux-mêmes :
- `okx-mcp value flows` les compare aux flux déclarés : même monnaie, quantité à 1 % près, date à 3 jours près ;
- les achats P2P, par carte ou en monnaie fiduciaire n’apparaissent jamais dans ces historiques : il faut les déclarer ;
- une fois la comparaison juste, `okx-mcp value flows -accept` fait compter les flux détectés à partir de maintenant, ou de `-from DATE`. Cette option ne s’accepte qu’en ligne de commande.

`okx-mcp value import -file FILE` lit une base de départ, des `deposits`, des `withdrawals` et des `snapshots` au format de `state.json` d’okx-trading, en ignorant les autres clés. Il a besoin de la clé API enregistrée, Read suffit, même s’il ne lit qu’un fichier : il demande seulement à OKX la configuration du compte, pour ranger les lignes sous le compte de la clé. Seul `value report -offline` fonctionne sans clé. Un dépôt donne `time`, `amount` (sa valeur en USDT à l’arrivée) et, pour un coin, `asset` et `qty`. Une base importée remplace la précédente ; sans elle, le premier instantané sert de base. `value report` reprend l’outil, `value record` collecte seulement, et `data stats` compte l’historique. Avec `serve -hide-amounts`, le rapport ne garde que les pourcentages.

### Liste de surveillance et événements

`okx-mcp watch` tient une liste locale de paires à surveiller, chacune avec des détecteurs intégrés ou des [détecteurs en plugin](#détecteurs-en-plugin), et range ce qu’ils trouvent comme événements dans le [magasin de données local](#magasin-de-données-local). Aucune clé n’est nécessaire. Un passage lit les bougies publiques (le magasin d’abord, puis OKX pour les bougies clôturées manquantes), fait une requête de tickers Spot, lit les ordres ouverts du journal et la base d’actualités locale. Il ne passe, ne modifie et n’annule jamais d’ordre. Un agent lit la liste avec `watch_list` et les événements avec `get_watch_events`. Il ne peut modifier la liste que sur un serveur lancé avec `-enable-watch-write`.

```sh
okx-mcp watch add SOL-USDT -detectors price-cross:65.16:up,big-move,rsi -ttl 7d -note "stop F SOL-12" -held
okx-mcp watch add '*' -detectors order-touch   # chaque paire Spot USDT avec un ordre ouvert dans le journal
okx-mcp watch                                  # la liste (watch list)
okx-mcp watch once                             # un passage ; code de sortie 3 si un événement action est apparu
okx-mcp watch events -severity action -since 2026-12-21
okx-mcp watch wait -timeout 1h                 # attend un nouvel événement action ; code de sortie 3
okx-mcp watch pause SOL-USDT                   # resume, remove
okx-mcp watch add-from-scan -file scan.json -top 5 -ttl 7d
okx-mcp watch ack 12,13 -note "ordre toujours ouvert"   # events -unacked montre les autres
okx-mcp watch changes                          # qui a modifié la liste, et quand
```

| Détecteur | Événement | Gravité par défaut |
|---|---|---|
| `price-cross:PRIX:up\|down` | Le plus haut ou le plus bas en 5 minutes depuis le dernier passage a franchi le prix | action |
| `big-move[:PCT_1H:PCT_4H]` | Variation d’au moins 3 % en 1 h ou 4 % en 4 h pour BTC et ETH, 5 % et 8 % pour les autres | action en baisse ou si détenue, sinon info |
| `rsi[:BAS:BAISSE:HAUT:HAUSSE]` | `oversold-dip` : RSI(14) des bougies d’une heure ≤ 25 et variation sur 24 h ≤ −8 % ; `overbought-spike` : ≥ 78 et ≥ +10 % | creux en action ; pic en info, en action si détenue |
| `volume-spike[:RATIO:PCT]` | Volume de la dernière heure au moins 4 fois la moyenne horaire sur 24 h, avec un mouvement d’au moins 2 % en 1 h | info |
| `daily-close-level:PRIX:below\|above:1d\|1d_okx` | La dernière clôture quotidienne a passé le niveau (`1d` clôt à 00:00 UTC, `1d_okx` à 16:00 UTC) | action |
| `regime:JOURS:1d\|1d_okx` | La clôture quotidienne est passée de l’autre côté de sa moyenne simple sur JOURS (2 à 200) | action |
| `news-risk` | Actualité de sécurité, de retrait de cotation ou de panne réseau sur l’actif dans les dernières 24 h, d’après la base locale | action |
| `order-touch` | Le prix, le déclencheur ou une jambe TP/SL d’un ordre ouvert du journal était dans la fourchette depuis le dernier passage : il a peut-être été exécuté | action |
| `range-swing:PAS:MIN[:HEURES]` | Au moins MIN allers-retours par jour de PAS % sur les clôtures horaires des HEURES dernières (6 à 96, 48 par défaut) | info |

`@info` ou `@action` après un détecteur fixe sa gravité, comme `big-move@info`. `price-cross` et `regime` notent le prix ou le régime au premier passage et signalent à partir du suivant. Les mesures et les seuils reprennent `watch.py` d’okx-trading : rejoués sur le 19 décembre 2026 avec 19 paires, les deux donnent les mêmes 51 alertes. Une différence : une clôture quotidienne est désignée par son heure de clôture (`2026-12-21 16:00 UTC`), là où `watch.py` donne le jour d’ouverture de la bougie.

- **Dédoublonnage.** Chaque événement a une clé ; la même clé n’est enregistrée à nouveau qu’après son délai : 4 heures pour les mouvements, creux, volumes et ordres touchés, 24 heures pour les pics et les ranges, 36 heures pour les clôtures quotidiennes et les régimes, 7 jours pour une actualité. Les événements sont gardés 90 jours et leurs identifiants ne sont jamais réutilisés : `after` sert de curseur.
- **Entrées.** 200 au plus, chacune avec 10 détecteurs au plus et une note de 200 caractères. L’identifiant est la paire, ou `orders` pour `*` ; `-id` ajoute une seconde entrée sur la même paire et `-replace` en modifie une. `-held` marque une paire détenue. `-ttl` (par exemple `7d` ou `12h`, un an au plus) retire l’entrée à son expiration. `-source` vaut `user` ou `agent`.
- **Passages.** `watch once` fait un passage tout de suite. `watch serve -interval 5m` en fait jusqu’à interruption, et `daemon run` en fait aussi un toutes les `-watch-interval` (5 minutes par défaut, 0 pour désactiver) quand la liste n’est pas vide : un seul démon par magasin, comme pour le [démon de collecte](#démon-de-collecte). Chaque passage couvre la fourchette en 5 minutes depuis le dernier passage réussi de la paire (15 minutes la première fois). Une paire qu’OKX ne permet pas de compléter est signalée dans `last_error` et reprise au passage suivant. Avec 60 paires, le premier passage, qui remplit le magasin, a pris 58 s, et les suivants 19 s.
- **Modifications par un agent.** `serve -enable-watch-write` ajoute quatre outils : `watch_add`, `watch_remove`, `watch_pause` et `ack_watch_event`. Ils ne modifient que la liste locale, jamais le compte. Une entrée ajoutée ainsi a la source `agent` et expire toujours, au bout de 7 jours sauf `ttl` contraire. Chaque modification de la liste est journalisée avec son origine : `cli` pour ce terminal, `mcp` pour un agent, `scanner` ou `expiry`. `watch changes` les liste. `-tags` (ou `tags`) rattache une entrée à cinq étiquettes d’ordre au plus, comme `F-SOL-12`.
- **Une veille aveugle le dit.** L’absence d’événement peut vouloir dire que rien ne s’est passé, ou que personne ne regardait.
  - Quand une paire n’a plus de données de marché depuis 10 minutes, sur deux passages au moins, la veille enregistre un seul événement `watch-blind` (action) pour les paires concernées, puis `watch-restored` (info) au retour des données, avec la durée du trou.
  - Quand aucun passage n’a lieu, parce que le démon est arrêté ou bloqué, rien ne peut enregistrer d’événement. `watch_list` (`runner.blind`, `runner.warning`) et `get_watch_events` (`warning`) le disent alors, `watch list` et `watch events` avertissent sur la sortie d’erreur, et `watch wait` se termine avec le code 4 après `-blind-after` (15 minutes par défaut, 0 pour jamais). Un passage est en retard après 15 minutes, ou deux fois et demie l’écart habituel entre passages.
- **Acquittement.** `watch ack` ou `ack_watch_event` marque des événements comme traités, avec une note ; un événement garde son premier acquittement. `watch events -unacked` et `unacked` montrent les autres.
- **Scanner de ranges.** `add-from-scan` lit une sortie du [scanner de ranges](#scanner-de-ranges) et surveille ses meilleures paires retenues comme entrées `scanner`, avec `range-swing` au plus petit pas, `big-move` et `news-risk`. Une entrée `user` ou `agent` sur la même paire est laissée telle quelle. Une entrée `scanner` rejetée par deux analyses de suite est retirée.

`watch_list` indique aussi si un démon tient le magasin et comment s’est passé son dernier passage de surveillance. Sans démon, les événements n’apparaissent que lorsque l’utilisateur lance un passage.

### Détecteurs en plugin

Une entrée de veille peut aussi lancer un plugin approuvé qui déclare la capacité `watch-detector` dans son manifeste. On le nomme `plugin:ID` parmi les détecteurs, avec `@info` ou `@action` comme les autres, trois au plus par entrée. `-params` (ou `plugin_params` dans `watch_add`) donne à chacun ses paramètres : un objet JSON par identifiant de plugin, de 4 Kio au plus chacun, vérifié contre le schéma d’entrée du plugin à l’ajout de l’entrée. Le plugin doit déjà être approuvé, comme pour `plugins run`.

```sh
okx-mcp plugins enable tier-ladder-detector
okx-mcp watch add OP-USDT -id op-ladder -detectors plugin:tier-ladder-detector,big-move \
  -params '{"tier-ladder-detector":{"step_pct":2,"tiers":4}}'
okx-mcp watch once
```

- **Entrée.** À chaque passage de l’entrée, le cœur lance le plugin une fois par paire, avec l’approbation, l’empreinte et la limite de temps de tout plugin (10 s au plus), et 50 lancements de plugin au plus par passage. Le plugin reçoit `{"watch":{...}}` : l’entrée, la paire, ses paramètres, l’état qu’il a rendu la fois précédente (`null` au début), le dernier prix, l’heure du passage précédent, et les dernières bougies clôturées, 199 de 5 minutes et 250 d’une heure, suivies de la période en cours (99 de chaque pour une paire sans cet historique). Un plugin qui déclare aussi la capacité `watch-indicators` reçoit les [indicateurs](#indicateurs-conservés) de ces deux périodes, pour la dernière bougie clôturée et pour celle en cours. Un détecteur en plugin ne déclare pas de `data_requests` et n’a besoin ni de réseau ni de clé.
- **Sortie.** Il renvoie `{"events":[...],"state":{...}}`. Chaque événement a un `kind` (lettres minuscules, chiffres et tirets), une `severity`, un message de 300 caractères au plus, une `key` de dédoublonnage, des données facultatives de 4 Kio au plus et un délai de 7 jours au plus (4 heures par défaut). Un passage prend 10 événements au plus. Si l’un enfreint une règle, le cœur rejette tout le résultat et le `last_error` de l’entrée dit pourquoi. Les événements portent le détecteur `plugin:ID` et sont enregistrés, dédoublonnés et acquittés comme les autres.
- **État.** Un objet de 16 Kio au plus, gardé dans le magasin pour le passage suivant de cette entrée et de cette paire, même si l’entrée est remplacée ou si seule la gravité change. Un état `null` garde le précédent ; un état inutilisé pendant 8 jours est supprimé.
- **Où il tourne.** `watch once`, `watch serve` et `daemon run` trouvent les plugins avec `-plugins-dir` et leurs approbations avec `-config-dir`, comme `plugins`. Sans dossier de plugins, ces détecteurs échouent sur leur seule entrée.

En Go, `plugin.MainDetector` lit le passage et décode les paramètres dans votre propre type, et `plugintest.RunDetector` le teste. L’exemple [tier-ladder-detector](plugins/tier-ladder-detector/README.fr.md) suit une échelle de paliers virtuelle comme `tier_grid.py` la trade, et signale `tier-sell`, `tier-buyback` et `tier-stop` (action), et `ref-trail` (info). Rejoué heure par heure sur 1 200 bougies synthétiques avec trois réglages, il donne les mêmes allers-retours, stops de hausse et paliers en attente que [`backtest_ladder`](#échelle-de-paliers-stratégie-t).

[sr-swing-detector](plugins/sr-swing-detector/README.fr.md) suit la stratégie F d’okx-trading : un swing entre support et résistance, du côté de la tendance sur 7 jours. Il signale l’entrée à placer, quand elle doit bouger, et quand l’entrée, la prise de profit ou le stop est touché, avec les indicateurs horaires comme contexte. Ses niveaux sont ceux de `watch.py` sur 250 passages tirés des bougies réelles de cinq paires.

<a id="core-and-trading-buckets"></a>
## Poches du portefeuille

```sh
okx-mcp buckets set -core BTC,ETH,SOL -trading SUI,ADA,DOT,USDT -weekly-target 100
okx-mcp buckets show
```

Chaque liste fournie remplace la poche correspondante. Un actif appartient à une seule poche. Les actifs restants sont classés `unassigned`. Inclure les stablecoins dans la poche de trading pour y compter la trésorerie.

Lors de l’ajout d’un actif à la poche de trading, la commande relève sa quantité sur Trading, Funding et Simple Earn Flexible, ainsi que son prix en USDT. Le suivi démarre à cette valeur. L’option `-restart` recrée les références de tous les actifs de trading.

`get_buckets` calcule le résultat réalisé au coût moyen, frais compris, par ordre de vente et par semaine depuis le lundi à 00 h UTC. Les frais en OKB ou dans une autre devise utilisent le cours actuel. Le rapport affiche jusqu’à douze semaines. Il couvre les échanges Spot contre USDT et USDC depuis l’entrée dans la poche, dans la limite de trois mois et de 1 000 exécutions par paire. Vérifier `incomplete` et les quantités sans transaction identifiable dans `untracked_quantity`. Ces dernières sont exclues du résultat.

Le serveur MCP lit la répartition sans la modifier. Par défaut, la commande enregistre `buckets.json` dans le dossier de configuration utilisateur, par exemple `~/.config/okx-mcp/` sous Linux. Pour partager un autre fichier entre le terminal et le serveur, définir `OKX_BUCKETS_FILE` pour les deux.

<a id="configuration-without-the-keychain"></a>
## Variables d’environnement

Les trois identifiants se fournissent ensemble et ont priorité sur le trousseau. Les autres variables définissent les valeurs par défaut des options correspondantes. Un argument explicite est prioritaire. Pour les booléens, `1`, `true` et `yes` sont reconnus comme vrais. `okx-mcp help env` rappelle les noms sans afficher les secrets.

| Variable | Effet |
|---|---|
| `OKX_API_KEY` | Clé API |
| `OKX_API_SECRET` | Secret de la clé |
| `OKX_API_PASSPHRASE` | Phrase secrète associée |
| `OKX_DEMO` | Sélection de la démonstration pour les commandes compatibles |
| `OKX_ENABLE_TRADING` | Ajout des outils de trading dans `serve`, désactivé par défaut |
| `OKX_MAX_ORDER_USDT` | Plafond estimé par ordre, 1 000 USDT par défaut |
| `OKX_HIDE_AMOUNTS` | Masquage des montants du compte dans `serve` et blocage de l’export `dashboard` |
| `OKX_PLUGINS_DIR` | Répertoire absolu des [plugins locaux](#plugins-locaux). |
| `OKX_CONFIG_DIR` | Dossier absolu des poches, du suivi du risque et des approbations de plugins. Voir [Emplacements de configuration](#emplacements-de-configuration). |
| `OKX_BUCKETS_FILE` | Fichier de répartition du portefeuille |
| `OKX_BOOKS_DIR` | Dernières captures MCP vérifiées, par défaut `okx-mcp/books` dans le cache utilisateur |
| `OKX_DATA_DIR` | Dossier absolu du magasin de données local (`live.db`, `demo.db`), par défaut `okx-mcp/data` dans le dossier de données utilisateur |
| `OKX_CANDLES_DIR` | Cache de bougies des versions précédentes, par défaut `okx-mcp/candles` dans le cache utilisateur, importé dans le magasin |

`snapshot` crée des exports horodatés sans écraser les précédents. Sous Unix, le dossier doit avoir les permissions `0700` et les fichiers sont créés en `0600`. Éviter de versionner les configurations contenant des secrets ou les données du compte.

<a id="troubleshooting"></a>
## Dépannage

| Code ou symptôme | Vérification |
|---|---|
| `50101` | Environnement de la clé et option `-demo` |
| `50102` | Horloge système, synchronisation NTP et état de la demande avant toute nouvelle tentative |
| `50105`, `50111`, `50119`, `50113` | Phrase secrète, clé, secret ou signature |
| `50110` | Liste des adresses IP autorisées |
| `50120` ou refus de permissions | Vérifier `okx-mcp status` et le mode du serveur |
| Tous les appels expirent après un changement de réseau | Avant la 1.4.1-beta, un processus pouvait garder une connexion morte une quinzaine de minutes. Le relancer, puis vérifier avec `get_order` tout ordre envoyé entre-temps. |
| `50011` ou HTTP 429 | Limitation de débit, attendre la fin de la pause |
| `51008`, `51131` | Solde disponible |
| `51121` | Taille minimale et multiple du lot avec `get_instrument` |
| `run_skill` indisponible | Vérifier `configured`, puis `refresh_plugins` et le statut de ce nom. |
| Ancienne version dans le terminal | Comparer `okx-mcp version` et `./okx-mcp version`, puis vérifier le chemin du client MCP |
| `watch wait` sort avec le code 4, ou un événement `watch-blind` | La veille ne voit plus le marché. Vérifier `daemon status`, relancer le démon au besoin, puis contrôler sur OKX les ordres ouverts et les stops pour la durée du trou. |
| `watch once` ou `watch wait` sort avec le code 3 | Un événement action a été enregistré ; ce n’est pas une erreur. Le lire avec `watch events -severity action`. |
| Une entrée de surveillance affiche `last_error` | Cette paire n’a pas pu être lue ou évaluée au dernier passage, par exemple un `regime` sans assez de bougies quotidiennes ; les autres paires ont été évaluées. Pour un détecteur en plugin, vérifier qu’il est activé et que le démon utilise les mêmes `-plugins-dir` et `-config-dir`. |
| `data store schema N is newer than this okx-mcp` | Un binaire plus récent a mis le magasin à niveau. Mettre celui-ci à jour, puis relancer tous les processus okx-mcp qui partagent le magasin. |

## Stops suiveurs

L’outil optionnel `place_trailing_stop` utilise un [ordre algorithmique OKX](https://www.okx.com/docs-v5/en/#order-book-trading-algo-trading-post-place-algo-order).
Après confirmation explicite, renseignez `instrument` et `size`, puis choisissez un seul écart.

- `callback_ratio` est une fraction positive inférieure à 1. La valeur `0.02` représente 2 %.
- `callback_spread` est un écart de prix positif aligné sur le pas du marché.

Sans `activation_price`, le suivi commence immédiatement. Pour différer le suivi, le serveur
exige un prix supérieur au dernier cours pour une vente, inférieur pour un achat.
En Spot au comptant, la taille est une quantité de base à vendre. Le plafond en USDT utilise
le prix d’activation ou le dernier cours. Le montant final peut différer de cette estimation.

Sur un perpétuel linéaire, la taille fixe en contrats ne doit pas dépasser la position ouverte.
`position_side` et `margin_mode` permettent de la sélectionner. Le serveur déduit le sens de fermeture.
`algo_id` permet de retrouver l’ordre avec `get_open_orders` et de l’annuler avec `cancel_algo_order`.
L’accusé de réception ne confirme aucune exécution.

## Ordres à déclenchement indépendants

`place_trigger_order` crée un [ordre algorithmique indépendant](https://www.okx.com/docs-v5/en/#order-book-trading-algo-trading-post-place-algo-order)
avec `instrument`, `side`, `size`, `trigger_price` et `order_price`. Ce dernier champ doit indiquer
une limite positive ou le mot `market`. L’outil ne place aucun ordre parent.

En Spot, la source du seuil est `last`. Pour un achat Spot au marché, fournissez explicitement
`size_unit` égal à `quote` et le montant à dépenser en devise de cotation. Les autres ordres Spot
utilisent la quantité de base. Sur perpétuel linéaire, la taille compte les contrats. Les mêmes
règles de position et de réduction que pour `place_order` s’appliquent. La source
`trigger_price_type` peut aussi être `mark` ou `index`.

Le serveur vérifie le plafond sur la limite ou le cours courant, puis sur la valeur au seuil
en retenant le plus haut des deux prix pour un ordre limité. L’acceptation du déclencheur
ne garantit ni le prix ni l’exécution. Vérifiez l’état avec `get_open_orders`.

## Ordres groupés

Après confirmation du lot, `place_batch_orders` accepte une liste `orders` de 1 à 20 objets
au format de `place_order`. Le serveur valide toutes les lignes avant l’unique
[requête groupée OKX](https://www.okx.com/docs-v5/en/#order-book-trading-trade-post-place-multiple-orders).
Une erreur locale bloque le lot entier. Pour chaque instrument, la somme des estimations
soumises au plafond doit aussi respecter ce plafond, sans compensation entre achats et ventes.

Dans `results`, l’ordre des lignes suit la demande. Les réponses sont associées par
`client_order_id`. `accepted` indique un accusé de réception, `rejected` un refus et `unknown`
une issue incertaine, par exemple si un identifiant manque ou apparaît deux fois.
En cas de réponse partielle, vérifiez les lignes incertaines avec `get_order`.
Ne renvoyez jamais automatiquement le lot.

## DCA automatisé en simulation

```sh
okx-mcp automate -input examples/automation/dca.json
```

[Programme d’exemple](examples/automation/dca.json) avec 50 USDT fictifs, par tranches de 25. `dca.start_ms` est une date Unix en millisecondes, `interval_ms` la durée d’une période et `amount_usdt` le plafond par achat. La première cotation exécutable de chaque période déclenche au maximum un achat. Les périodes manquées ne sont jamais rattrapées. Chaque achat consomme une tranche du budget programmé, même si l’arrondi au lot laisse des USDT sur le compte. Aucun achat partiel sur la dernière tranche.

Chaque lancement initialise un portefeuille fictif indépendant, sans clé ni envoi d’ordre. Fournir les filtres Spot de la devise de base contre USDT dans `market`, le budget total dans `budget_usdt` et éventuellement `fee_bps` dans la devise reçue (zéro par défaut). Pour le rejeu, fournir 1 à 10 000 cotations chronologiques `quotes` avec prix et tailles en chaînes décimales. Un doublon exact est ignoré. Le courtier exige une quantité entièrement disponible au meilleur prix et applique les filtres du scénario. Une ligne JSON par décision indique la cotation, le motif et l’exécution éventuelle. La dernière contient le bilan, valorisé au dernier prix acheteur.

Pour observer des cotations publiques, retirer `quotes` et ajouter par exemple `-watch 1m -count 60`. L’intervalle minimal est de 5 secondes et le nombre de relevés de 1 à 10 000. Une réponse incohérente ou vieille de plus de 15 secondes interrompt la simulation. Conserver la sortie et le programme pour reproduire un essai. Le redémarrage réinitialise le budget.

## Grille Spot en simulation

```sh
okx-mcp automate -input examples/automation/grid.json
```

Le [scénario de grille](examples/automation/grid.json) emploie le [même format de cotations et de bilan que le DCA](#dca-automatisé-en-simulation). Choisir une seule règle par fichier. `grid.levels` contient 2 à 101 prix strictement croissants, multiples du pas. Chaque intervalle reçoit une part égale du budget, ici 50 USDT fictifs sur chacun des deux intervalles. L’achat se fait si le meilleur vendeur atteint ou passe sous la borne basse. La vente attend un meilleur acheteur au moins égal à la borne haute.

Chaque intervalle a au plus un cycle ouvert. Une seule décision par relevé, ventes prioritaires du bas vers le haut, puis achats du haut vers le bas. `buy_level` et `cycle` relient les deux opérations. La taille doit permettre une revente après frais. Les reliquats et gains restent isolés, les pertes diminuent le capital de l’intervalle concerné.

## Stratégie Spot et journal de simulation

```sh
okx-mcp automate -input examples/automation/strategy.json -journal essai.jsonl
```

La [stratégie d’exemple](examples/automation/strategy.json) engage au plus 50 USDT fictifs sur 100 à la fois. `strategy.entry` est le prix vendeur maximal pour entrer, `target` le prix acheteur minimal pour sortir, `stop` le prix acheteur qui suspend définitivement les entrées de cet essai. Imposer `stop < entry < target`, une enveloppe `amount_usdt` et une limite `max_entries` de 1 à 10 000. Les gains restent à part. Une sortie faute de profondeur au stop reste prioritaire au prochain relevé même en cas de rebond. Son prix effectif peut différer du seuil. Vérifier les réserves restantes à la fin du scénario.

Comme pour le [DCA](#dca-automatisé-en-simulation) et la [grille](#grille-spot-en-simulation), la sortie JSONL journalise chaque décision et chaque exécution fictive. `-journal` crée en plus un fichier local privé distinct, sans écrasement, avec le programme en première ligne, les décisions puis le bilan. L’absence de bilan indique une exécution interrompue ou incomplète.

## Blocage des entrées selon le drawdown

Le serveur local conserve la plus haute valeur en USD observée lors des contrôles d’entrée dans le [solde Trading OKX](https://www.okx.com/docs-v5/en/#trading-account-rest-api-get-balance) (`totalEq`). Il suspend l’augmentation d’exposition dès que la baisse depuis ce sommet atteint `-max-drawdown-bps` (1 à 9 999 points de base, 500 par défaut selon le scénario expérimental). Un contrôle ultérieur au-dessus du plancher permet la reprise. La première mesure valide initialise la référence. Le calcul utilise les valeurs brutes, dépôts et retraits compris. Il ne surveille pas les variations entre deux contrôles.

Sont contrôlés avant envoi les entrées ordinaires ou conditionnelles, les modifications potentiellement risquées, les lots entiers contenant une entrée et les augmentations de levier. Les annulations, clôtures, réductions garanties sur perpétuels, ventes Spot au comptant sans emprunt et diminutions strictes de taille sans changement de prix restent possibles sous les autres contraintes existantes. Le serveur ne modifie aucun ordre déjà ouvert.

Le sommet persiste dans le dossier de configuration utilisateur sous `okx-mcp/risk`, séparément par compte et environnement. Une donnée absente, un `uTime` vieux de plus de 60 secondes ou en avance de plus de 5 secondes, un verrou occupé ou un sommet illisible bloque les entrées. Après un arrêt brutal, vérifier qu’aucun contrôle ne tourne avant de retirer un éventuel dossier vide `.lock`. Conserver le dossier du compte et son fichier `peak-usd` lors des migrations.

`okx-mcp risk show [-demo]` compare le sommet enregistré à la valeur Trading actuelle après un contrôle en lecture de la clé, et affiche le plancher, le recul en points de base et l’éventuelle suspension des entrées. Passer le même `-max-drawdown-bps` qu’à `serve`. `-offline` liste les sommets enregistrés sans contacter OKX. Après un retrait, `okx-mcp risk rebase [-demo]` affiche le changement proposé puis s’arrête. Le relancer avec `-confirm` sur la ligne de commande remplace le sommet par la valeur actuelle et ajoute le changement à `risk/rebase.jsonl`. Un fichier de configuration ne peut pas fournir `-confirm`, et le serveur MCP n’abaisse jamais le sommet.

## Plan obligatoire avant une entrée

**Changement de format** pour les clients qui utilisent les outils optionnels. Les nouvelles entrées de `place_order`, `place_trigger_order`, chaque ligne d’entrée de `place_batch_orders` et les modifications potentiellement risquées de `amend_order` exigent désormais un objet `plan` validé par l’utilisateur. Les réductions décrites [plus haut](#blocage-des-entrées-selon-le-drawdown) restent possibles sans plan. La protection `place_tp_sl` sur Spot exige le mode comptant sans emprunt.

| Champ du plan | Contrôle |
|---|---|
| `reason` | Motif de l’entrée, non vide, 500 octets maximum |
| `max_size` | Plafond décimal de taille totale dans l’unité de l’ordre |
| `invalidation_price` | Prix décimal au pas de cotation, inférieur à la référence pour un achat, supérieur pour une vente |
| `cost_bps` | Frais et glissement aller-retour estimés, entier de 1 à 9 999 |
| `budget_usdt` | Perte prévue maximale, décimal positif inférieur ou égal à `-max-risk-usdt` (5 par défaut) |

La perte estimée vaut le notionnel USDT multiplié par la somme de la distance relative à l’invalidation et des coûts en fraction. La référence est la limite, le dernier prix pour le marché ou le seuil pour une exécution au marché différée. Un stop attaché doit correspondre à l’invalidation et son prix limite est retenu s’il est plus défavorable. Chaque ligne doit respecter son budget, et la somme des pertes estimées d’un lot doit rester sous le plafond du serveur. Le plan ne crée pas de stop. Les exécutions réelles peuvent s’écarter de l’estimation. Le plafond porte sur une demande et ne cumule pas les demandes successives.

Le plugin [plan-builder](plugins/plan-builder/README.fr.md) calcule ce plan hors ligne avec la même estimation, à partir du prix, de la taille, du lot, du pas et du stop ou, pour un rachat sans stop, d’une invalidation estimée sous le prix. Il réduit une entrée trop risquée au plafond au lieu de la fractionner et renvoie `NO_PLAN` quand aucun plan ne tient. Partir de `get_fee_rates` pour `cost_bps`.

Un achat Spot qui referme une vente Spot exécutée peut citer l’identifiant OKX de la vente dans `closes` au lieu d’un `plan`, avec `place_order` ou `place_trigger_order`. Le serveur lit la vente chez OKX : ce doit être une vente Spot de la même paire sur le même compte, exécutée, mise à jour il y a moins de 90 jours (la profondeur de l’historique des ordres OKX), avec des frais éventuels payés dans la devise de cotation. L’ensemble des achats qui referment une vente coûte au plus son produit net de frais. La limite porte sur la valeur et non sur la quantité : un rachat plus bas peut rendre un peu plus de coins que vendus. Le serveur consigne chaque achat de clôture dans un registre par compte sous `risk/closes/` avant l’envoi et relit les précédents chez OKX : ce qu’un achat a dépensé et ce qui reste ouvert comptent, un achat annulé sans exécution ne compte pas, un stop-achat garde toute sa valeur réservée. Un achat de clôture au marché se dimensionne en devise de cotation (`size_unit` `quote`) pour que son coût soit connu. Le plafond par ordre et le blocage selon le drawdown s’appliquent sans changement. `closes` est refusé dans un lot, et agrandir un achat de clôture avec `amend_order` exige un plan. Les refus sont consignés dans `risk/refusals.jsonl` avec le motif `closes`. Le registre relie chaque achat à sa vente pour un futur bilan par stratégie.

Les refus des contrôles locaux d’entrée sont consignés par catégorie dans `okx-mcp/risk/refusals.jsonl` sous le dossier de configuration utilisateur, avec l’heure, l’outil et l’environnement. Le plan reste local. Les erreurs de protocole avant le gestionnaire MCP et les réponses de la plateforme sont hors de ce journal.

## Archive locale des exécutions

```sh
okx-mcp archive -file spot.json -market SPOT -since 2026-01-01
okx-mcp archive -file spot.json -market SPOT
okx-mcp archive -file spot.json -show
```

Les deux premières commandes exigent une clé de lecture seule. Prévoir un fichier privé par compte, environnement (`-demo` si nécessaire) et marché (SPOT, MARGIN, SWAP, FUTURES ou OPTION). Le premier passage fixe la date de départ UTC. Par défaut, la synchronisation remonte à 88 jours pour rester dans la [fenêtre de trois mois d’OKX](https://www.okx.com/docs-v5/en/#order-book-trading-trade-get-transaction-details-last-3-months). Le dernier relevé s’arrête une minute avant la synchronisation. Relancer régulièrement pour conserver les exécutions au-delà de trois mois, sans purge automatique. La commande ne programme aucune tâche.

Le résumé contient `since_ms`, `through_ms`, `count` et `gaps` (intervalles inclusifs en millisecondes Unix). Une période hors fenêtre est signalée, y compris si la date initiale est trop ancienne. Une requête complète sans exécution compte comme couverte. Une livraison tardive au-delà des 24 heures de recouvrement peut échapper au relevé. Les pages utilisent `ts` et `billId`, le classement utilise `fillTime` si disponible. Identifiants répétés identiques fusionnés, conflit, page en boucle, échec ou dépassement de 1 000 pages sans remplacement du fichier.

`-show` affiche hors ligne l’intégralité du JSON, montants et identifiants compris. Le dossier parent doit exister. Les écritures utilisent un fichier temporaire privé et un verrou `.lock`. Après une interruption, vérifier l’absence de processus actif avant de retirer un verrou résiduel.

## Courbe du capital Trading

```sh
okx-mcp equity -file serie.json -input examples/equity.json -svg capital.svg
okx-mcp equity -file serie.json
```

L’[exemple hors ligne](examples/equity.json) crée une série locale et un nouveau graphique SVG. Les relevés `samples` contiennent `at_ms` et `equity_usd`. Dans un fichier distinct, `-record` ajoute un relevé du compte Trading avec une clé de lecture seule. Répéter à chaque date souhaitée. La commande refuse de mélanger environnements, comptes et relevés fictifs. Sans option de saisie, elle relit le fichier hors ligne.

Déclarer les transferts externes au périmètre Trading dans un fichier JSON contenant `flows`, puis le passer à `-input`. Chaque mouvement a un `id` stable, un `at_ms` Unix après le premier relevé et au plus tard au dernier, un `kind` (`deposit` ou `withdraw`) et un `amount_usd` positif valorisé au moment du transfert. Les doublons identiques sont ignorés et les conflits refusés. L’import de mouvements seuls convient aussi aux séries de compte.

La courbe corrigée soustrait les dépôts nets des retraits cumulés à chaque relevé. `pnl_usd` est la différence avec le capital initial, en USD. Dans l’exemple, 1 180 USD finaux moins 100 d’apports nets et 1 000 initiaux donnent 80 USD de performance. Un flux omis fausse le résultat. Aucun transfert n’est déduit des exécutions. Le graphique contient les montants et reste indépendant du blocage des entrées.

## Alertes de prix locales

```sh
okx-mcp alerts -rules examples/alerts.json -state alertes-test.json -replay examples/prices.json
```

Définir de 1 à 100 [règles](examples/alerts.json) avec un `id` unique, une paire Spot USDT en majuscules, un seuil décimal `threshold` et une direction. `up` signale le passage de strictement en dessous à égal ou au-dessus. `down` fait l’inverse. La première observation initialise la référence sans notification. Il faut repasser du côté opposé pour réarmer la règle. Le [rejeu](examples/prices.json) accepte jusqu’à 10 000 relevés, chronologiques par paire.

Sans `-replay`, la commande lit les derniers prix publics sans clé toutes les minutes. Options `-interval` (minimum 5 s), `-count` (0 jusqu’à interruption) et `-bell` pour un signal sonore local si le terminal le permet. Les cotations absentes ou périmées interrompent le relevé. Les franchissements entre deux observations peuvent passer inaperçus.

Chaque notification est une ligne JSON en sortie standard. Aucune transmission à un tiers. Le fichier `-state` conserve les derniers prix et les 200 derniers franchissements avant leur affichage. Le réutiliser après redémarrage, choisir un autre fichier si les règles changent ou pour recommencer un rejeu.

## Tableau de bord Web local

```sh
okx-mcp equity -file demo-capital.json -input examples/equity.json
okx-mcp alerts -state demo-alertes.json -rules examples/alerts.json -replay examples/prices.json
okx-mcp dashboard -input examples/account.json -equity demo-capital.json -alerts demo-alertes.json -out compte.html
```

Ouvrir `compte.html` directement dans le navigateur. L’[exemple](examples/account.json) est fictif. Les quatre vues présentent les avoirs valorisés en USDT, les positions ouvertes, le capital Trading en USD corrigé des flux et les franchissements récents. La courbe dispose d’un tableau dépliable. Les fichiers `-equity` et `-alerts` sont facultatifs et peuvent avoir des dates différentes.

Pour produire un instantané de compte, remplacer `-input FILE` par `-account` avec une clé de lecture seule et éventuellement `-demo`. La série doit appartenir au même compte et au même environnement. L’option `OKX_HIDE_AMOUNTS=true` bloque la génération. Le fichier contient des montants privés, sans clé ni identifiant de position. Choisir un nouveau nom à chaque export. Le rapport ne lance aucun serveur et n’effectue aucune requête ni actualisation en arrière-plan.

## Accès mobile MCP sur réseau privé

La sous-commande distincte `mobile` est inactive par défaut. Elle expose uniquement `get_asset_price`, `get_instrument`, `get_open_interest` et `get_funding_rate`. Elle ne charge aucune clé OKX et n’hérite ni des outils de compte, ni des options de trading, ni des modules ou plugins locaux.

Interface de configuration, sans installation de service ni ouverture automatique de port.

```text
okx-mcp mobile -listen IP_PRIVÉE:PORT -cert CHAÎNE.pem -key CLÉ.pem -token-file JETON
```

Prévoir une IP privée explicite joignable par le téléphone sur le même réseau ou via un VPN privé, un certificat TLS valide pour cette IP et reconnu par le téléphone, et une clé TLS privée. Le fichier de jeton local doit être privé (0600), contenir 32 octets aléatoires encodés en 64 caractères hexadécimaux et rester distinct des clés OKX. Le jeton est lu au lancement. Pour le révoquer, arrêter le service, changer le fichier et reconfigurer le client.

Le client natif doit prendre en charge TLS 1.3, le [transport MCP Streamable HTTP](https://modelcontextprotocol.io/specification/2025-11-25/basic/transports) sans session en POST sur `https://IP_PRIVÉE:PORT/mcp` et l’en-tête `Authorization: Bearer <jeton>`. Les clients imposant OAuth interactif ou un en-tête navigateur `Origin` ne sont pas compatibles. Aucun paramètre d’URL, aucune adresse générique. Quatre requêtes simultanées et corps de 64 Kio maximum par requête. Réserver cet accès au réseau privé.

## Plugins locaux

Depuis la racine, lancer `scripts/build-all-plugins.sh` pour compiler tous les plugins dans `build/all-plugins/`. Le [guide des scripts](scripts/README.fr.md#compiler-tous-les-plugins) détaille les chemins, les vérifications et la création des ZIP.

Pour [installer les plugins compilés](scripts/README.fr.md#installer-les-plugins-compilés), vérifier la destination avec `scripts/install-all-plugins.sh --dry-run` puis lancer `scripts/install-all-plugins.sh`. Les plugins restent désactivés. Le script utilise la CLI du dépôt sans remplacer le binaire installé.

Depuis le dépôt, utiliser `go run ./cmd/okx-mcp plugins list` pour tester la version en développement. Avec un binaire compilé depuis cette branche, les commandes suivantes fonctionnent hors ligne.

```sh
okx-mcp plugins list
okx-mcp plugins scan -json
okx-mcp plugins list -plugins-dir "$HOME/.local/share/okx-mcp/plugins"
okx-mcp config paths -json
```

`list` et `scan` relisent tous les paquets sans cache, sans installation et sans exécution. L’option `-plugins-dir` prime sur `OKX_PLUGINS_DIR`, puis sur le chemin utilisateur affiché par `config paths` (`plugins_dir` en JSON). Ce chemin reste indépendant de `-config-dir`. Sous macOS et Windows, le répertoire par défaut est `okx-mcp/plugins` sous le dossier de configuration utilisateur du système.

Exemple fictif avec deux paquets installés.

```text
PLUGIN         VERSION  LANGUAGE  COMPATIBILITY  STATUS    REASON
count-samples  1.2.0    Go        Compatible     Disabled
weekly-report  0.4.1    Rust      Incompatible   Disabled  core version outside supported range
```

Pour un identifiant présent dans la liste, `okx-mcp plugins info count-samples` ou `okx-mcp plugins help count-samples` affiche la description, les contraintes de version, un exemple et les deux schémas. Ajouter `-json` pour obtenir le manifeste complet. Les modules historiques de `skills/` et `strategies/` restent visibles via `list_skills` et ne sont pas automatiquement installés comme plugins.

### Approbation et exécution locales

**Utiliser uniquement des exécutables locaux de confiance.** Le processus enfant conserve les droits de l’utilisateur sur les fichiers et le réseau. Les limites ci-dessous encadrent les échanges et la consommation de ressources. Elles ne fournissent pas de sandbox. Vérifier la provenance et le code du paquet avant de l’approuver. Ne jamais fournir de secrets dans les entrées.

| Commande | Effet |
|---|---|
| `plugins doctor` | Vérifie les paquets, les schémas et les exemples. Renvoie un code non nul si un paquet est invalide ou incompatible. |
| `plugins validate ID` | Contrôle un paquet sans exécution ni approbation. Les schémas JSON doivent être autonomes, sans `$ref`, `$dynamicRef` ou `$recursiveRef`. |
| `plugins install [ID] -from DIR [-dry-run]` | Installe un plugin ou tout le lot depuis un répertoire parent absolu, sans écrasement ni approbation. `-dry-run` simule la copie. Seuls les plugins manquants sont installés. Les différences sont signalées. |
| `plugins enable ID` | Enregistre localement l’approbation de la version vérifiée sans la lancer. |
| `plugins test ID` | Exécute l’exemple du manifeste et vérifie la forme de la réponse. La correction métier nécessite des tests indépendants. |
| `plugins run ID -input FILE` | Lit un objet JSON depuis un fichier. Remplacer `FILE` par `-` pour l’entrée standard. |
| `plugins disable ID` | Révoque l’approbation, même si le paquet a été supprimé. |

Avec le [plugin de démonstration](plugins/count-samples/README.fr.md) installé et approuvé localement, les deux appels suivants produisent `{"count":3}`. Fournir uniquement les données. Le cœur ajoute l’enveloppe du protocole puis restitue l’objet `result`.

```sh
okx-mcp plugins test count-samples
printf '%s\n' '{"samples":[1,2,3]}' | okx-mcp plugins run count-samples -input -
```

La commande `config paths -json` indique le fichier d’approbations `plugins_file`. Pour utiliser un autre fichier, choisir le même `-config-dir` ou `OKX_CONFIG_DIR` à chaque appel. Les installations, les exécutions et les modifications des autorisations partagent le même verrou pour ce fichier. Après un arrêt brutal, si le dossier de verrouillage `plugins.json.lock` subsiste, vérifier que toute exécution et toute écriture sont terminées avant de retirer ce dossier vide.

Avant chaque lancement, le cœur relit le paquet et vérifie le chemin, le manifeste complet et l’empreinte de l’exécutable. Une modification, y compris une simple réécriture du manifeste, rend l’approbation inapplicable au nouveau contenu. Exécuter de nouveau `validate` puis `enable` après vérification. `disable` supprime l’approbation même pour la version précédente.

Le programme doit fonctionner seul depuis une copie temporaire vérifiée, dans un dossier privé autorisant l’exécution. Aucun argument de commande ni identifiant OKX n’est transmis par le cœur. Le programme reçoit un environnement minimal, avec une cible mémoire Go de 512 Mio. Sous Linux, `/usr/bin/prlimit` est requis et limite chaque processus à 2 Gio d’espace d’adressage et 10 secondes de processeur, ou le délai du plugin s’il est plus long. macOS et Windows conservent les limites de temps et d’échanges du protocole, sans plafond système de mémoire imposé par le cœur. L’annulation vise le groupe de processus sous Unix et le processus direct sous Windows.

### Architecture retenue

Le cœur de `okx-mcp` reste responsable des accès OKX, des clés, des contrôles de risque et des ordres. Les plugins d’analyse reçoivent des données et produisent des résultats consultatifs. Le [suivi](SUIVI_DEV.md#migration-des-modules-python-vers-go) distingue les étapes livrées des spécifications ci-dessous. Les [13 analyses locales](#modules-locaux-via-mcp) utilisent les plugins approuvés.

- **Développement** — Un répertoire par plugin sous `plugins/<id>/` dans le même dépôt, avec version, tests, compilation, dépendances, licence et README propres. Go est privilégié, avec le [SDK Go](sdk/go/) partagé. Le langage déclaré est informatif. Un autre langage peut implémenter le même protocole.
- **Distribution** — Chaque paquet contient son exécutable et son `manifest.json`. Un fichier `SKILL.md` peut expliquer à un agent quand utiliser l’analyse, les données à demander et les limites du résultat. Cette documentation est une donnée externe, sans autorité sur les permissions du serveur.
- **Découverte** — Le serveur local peut relire le catalogue au démarrage et sur demande. La CLI affiche `PLUGIN`, `VERSION`, `LANGUAGE`, `COMPATIBILITY` et `STATUS`. Les interfaces MCP sont `list_plugins`, `get_plugin_info`, `get_plugin_help`, `get_plugin_schema`, `refresh_plugins` et `run_plugin`. Les clients existants conservent `list_skills` et `run_skill`. Aucun ajout au serveur mobile.
- **Autorisation** — Découvrir un paquet ne lance aucun programme. L’exécution exige une approbation locale liée à l’identité du plugin, au manifeste, aux permissions et à l’empreinte de l’exécutable. Toute modification exige une nouvelle approbation. Un SHA-256 fourni par l’auteur permet de vérifier le contenu du paquet, sans établir son origine.
- **Isolation** — Réserver la première version aux programmes locaux de confiance. Un processus enfant hérite des droits système de son utilisateur. Une isolation système devra précéder toute prise en charge de code tiers non fiable. Aucun chemin, argument de lancement ou droit supplémentaire fourni par le modèle.

### Manifeste d’un plugin

Chaque sous-dossier fournit un `manifest.json` UTF-8 de 64 Kio maximum. Exemple de structure pour Linux x86-64, avec une empreinte fictive à remplacer par le SHA-256 du fichier distribué.

```json
{
  "id": "count-samples",
  "name": "Count Samples",
  "description": "Count the supplied samples.",
  "version": "1.2.0",
  "language": "Go",
  "protocol": "1.0",
  "core_min": "1.0.0-beta",
  "core_max_exclusive": "2.0.0",
  "platform": "linux/amd64",
  "executable": "plugin",
  "sha256": "0000000000000000000000000000000000000000000000000000000000000000",
  "permissions": [],
  "input_schema": {"type":"object","properties":{"samples":{"type":"array"}},"required":["samples"]},
  "output_schema": {"type":"object","properties":{"count":{"type":"integer"}},"required":["count"]},
  "example": {"samples":[1,2,3]}
}
```

Les champs ci-dessus sont obligatoires. `id` commence par une lettre minuscule et accepte minuscules ASCII, chiffres et tirets, sur 63 caractères au plus. `language` indique le langage de développement déclaré par l’auteur. Le cœur compare sa version SemVer à la borne basse incluse et à la borne haute exclue. Il vérifie séparément le protocole exact et la cible `GOOS/GOARCH`. `executable` désigne un fichier du même dossier. Les permissions doivent être vides. Les champs facultatifs sont `author`, `category`, `capabilities`, `timeout_ms` (0 ou absent pour 10 s, maximum 10 000 ms, ou 60 000 ms avec des données de marché) et [`data_requests`](#données-de-marché-pour-les-plugins). `capabilities` liste 8 noms distincts au plus, au format des identifiants ; `watch-detector` en fait un [détecteur en plugin](#détecteurs-en-plugin), qui ne déclare pas de `data_requests` ; avec elle, `watch-indicators` demande les indicateurs de chaque passage. L’inventaire contrôle la forme des schémas et de l’exemple. Les commandes `validate` et `doctor` effectuent une vérification approfondie sans lancer le programme.

### Règles de découverte

Le [gestionnaire](internal/pluginmanager/scan.go) inspecte chaque sous-dossier direct à chaque scan. Un répertoire absent donne un catalogue vide. Les liens symboliques vers des dossiers sont ignorés. Le manifeste et l’exécutable doivent être des fichiers ordinaires sans lien symbolique. L’exécutable doit être non vide, limité à 128 Mio, conforme à son empreinte et marqué exécutable sur les systèmes Unix ciblés.

La compatibilité déclarée (`Compatible`, `Incompatible`, `Unknown`) est indépendante de l’état du paquet. Un paquet complet est `Disabled` par défaut, puis `Enabled` après une approbation compatible. Un manifeste illisible, un exécutable altéré ou un identifiant dupliqué entraîne `Invalid`. Toutes les copies en conflit sont signalées. Les autres plugins restent visibles.

### Plugins d’analyse Go

Les [13 audits Python](docs/AUDITS_PYTHON.md) et les tests de portage couvrent 160 cas de référence, exemples et rejets compris. Les plugins ci-dessous se compilent séparément. Ils sont accessibles via `run_plugin` et `run_skill` après installation et approbation locales. Aucun plugin n’est installé par le serveur.

| Plugin | Version | Périmètre validé |
|---|---|---|
| [crypto-regime-analyzer](plugins/crypto-regime-analyzer/README.fr.md) | 1.0.0 | Score pondéré, zone et couverture, 15 références |
| [drawdown-circuit-breaker](plugins/drawdown-circuit-breaker/README.fr.md) | 1.0.1 | Pertes réalisées, séries et échéances UTC, 18 références |
| [position-sizer](plugins/position-sizer/README.fr.md) | 1.0.0 | Taille, frais et liquidation au stop, 11 références |
| [pre-trade-discipline-gate](plugins/pre-trade-discipline-gate/README.fr.md) | 1.2.0 | Checklist sans autorisation d’ordre, 10 références |
| [signal-postmortem](plugins/signal-postmortem/README.fr.md) | 1.0.1 | Métriques par source et rendement des signaux courts, 10 références |
| [technical-analyst](plugins/technical-analyst/README.fr.md) | 1.0.0 | Semaines ISO, retournements et pivots, 13 références |
| [trade-performance-coach](plugins/trade-performance-coach/README.fr.md) | 1.0.1 | Revue du processus, risques et règles proposées, 12 références |
| [trader-memory-core](plugins/trader-memory-core/README.fr.md) | 1.0.1 | Schéma et cycle de vie des thèses, 13 références |
| [weekly-performance-digest](plugins/weekly-performance-digest/README.fr.md) | 1.0.0 | Résultats réalisés par devise et durées de détention, 10 références |
| [backtest-expert](plugins/backtest-expert/README.fr.md) | 1.0.1 | Scores et résistance aux coûts du Spot et des perpétuels, 12 références |
| [residual-edge-analyzer](plugins/residual-edge-analyzer/README.fr.md) | 1.0.0 | Régression à 1–10 facteurs et diagnostics des résidus, 13 références |
| [strategy-pivot-designer](plugins/strategy-pivot-designer/README.fr.md) | 1.0.0 | Stagnation et alertes de coût ou de risque, 11 références |
| [trade-hypothesis-ideator](plugins/trade-hypothesis-ideator/README.fr.md) | 1.0.1 | Extraction et classement stable des hypothèses, 12 références |

Neuf autres plugins s’appellent avec `run_plugin`, ou par la [liste de surveillance](#détecteurs-en-plugin) pour les deux détecteurs.

| Plugin | Version | Rôle |
|---|---|---|
| [plan-builder](plugins/plan-builder/README.fr.md) | 1.0.0-beta | Construire le `plan` d’une entrée Spot avec la formule de perte du serveur, réduit au plafond de risque |
| [range-scanner](plugins/range-scanner/README.fr.md) | 1.0.0-beta | Classer les paires Spot USDT pour le trading en range, sur des données fournies par le cœur |
| [tier-ladder-detector](plugins/tier-ladder-detector/README.fr.md) | 1.0.0-beta | Détecteur de veille : suivre une échelle de paliers virtuelle et signaler les niveaux touchés |
| [sr-swing-detector](plugins/sr-swing-detector/README.fr.md) | 1.0.0-beta | Détecteur de veille : suivre un swing entre support et résistance du côté de la tendance |
| [news-impact-analyzer](plugins/news-impact-analyzer/README.fr.md) | 1.0.1-beta | Classer un titre daté et la réaction des prix qui le précède |
| [news-event-backtester](plugins/news-event-backtester/README.fr.md) | 1.0.0-beta | Rejouer un événement à la clôture de la minute suivante, avec les coûts |
| [news-market-strategy](plugins/news-market-strategy/README.fr.md) | 1.0.0-beta | Comparer la conservation à une vente, à un prix hypothétique |
| [count-samples](plugins/count-samples/README.fr.md) et [count-candles](plugins/count-candles/README.fr.md) | 1.0.0 et 1.0.0-beta | Exemples du protocole, sans et avec données de marché du cœur |

Pour comparer les paquets Go aux références sans Python, lancer `go test -count=1 ./internal/mcpserver -run '^TestSkillReferenceGo$' -v` depuis la racine. Le test utilise Bash, sed et sha256sum. Il compile les plugins portés dans des répertoires temporaires et vérifie leurs manifestes et réponses via le gestionnaire local. Les tests propres à chaque plugin sont décrits dans son README.

### Vérifier la distribution modulaire

Le [test MCP stdio](internal/mcpserver/skills_stdio_test.go) compile le cœur, le démarre seul depuis un dossier vide et vérifie les 13 entrées du catalogue avec `configured` à faux. Il compile tous les plugins en une commande, vérifie leur détection et le refus d’écrasement, puis valide les licences et approuve les 13 plugins du catalogue dans une configuration temporaire. Un second démarrage vérifie les 13 exemples par `run_skill` et `run_plugin` face aux références G00. Les exécutables fonctionnent sans dépôt ni interpréteur Python. Le compte, le trousseau et les approbations de l’utilisateur restent hors du test.

Depuis la racine, avec Go 1.26, Bash, sed et sha256sum, lancer les contrôles suivants. Sous Linux, l’exécution des plugins nécessite aussi `/usr/bin/prlimit`. Vérifier que le test stdio est exécuté et ne porte pas la mention `SKIP`.

```sh
go test -count=1 -v ./internal/mcpserver -run '^(TestSkillDistributionStdio|TestMCPBToolCatalog|TestAuditedThesisSchema)$'
```

Pour produire les six archives d’un module, suivre la procédure de distribution avec son identifiant. Par exemple, dans un répertoire de sortie temporaire neuf.

```sh
out=$(mktemp -d)
scripts/package-plugin.sh weekly-performance-digest "$out/weekly-performance-digest"
```

Pour les 13 portages, le test compare la [licence](#licence) et la notice de tiers aux deux fichiers de la racine.

### Tester le plugin de démonstration

Le programme [count-samples](plugins/count-samples/README.fr.md) version 1.0.0 compte les éléments directs d’un tableau JSON. Il dispose de son propre module Go, de tests, d’un modèle de manifeste et d’un [guide d’utilisation](plugins/count-samples/SKILL.md). Le script de test compile et approuve uniquement une copie temporaire, puis révoque cette approbation. Il ne lit pas le compte.

```sh
(cd plugins/count-samples && go test -race ./... && go vet ./...)
scripts/test-plugin.sh
```

Pour compiler le paquet seul, choisir un répertoire parent absolu distinct des sources. [Le script](scripts/build-plugin.sh) nécessite Bash, Go, sed et sha256sum. Il crée un sous-dossier avec l’exécutable et son empreinte dans le manifeste. Il refuse de remplacer un dossier existant. La compilation ne donne aucune autorisation.

```sh
scripts/build-plugin.sh count-samples "$PWD/build/local-plugins"
go run ./cmd/okx-mcp plugins list -plugins-dir "$PWD/build/local-plugins"
```

### Distribuer un plugin indépendamment

Depuis la racine, choisir un **nouveau** répertoire de sortie absolu. Le [script de distribution](scripts/package-plugin.sh) demande les prérequis de compilation du plugin et `unzip`. Il lance les tests du module et `go vet`, compile les six cibles Linux, macOS et Windows en amd64 et arm64, puis vérifie chaque archive ZIP et le fichier `SHA256SUMS`. Le répertoire `dist/` du cœur reste intact.

```sh
scripts/package-plugin.sh count-samples "$PWD/build/plugins/count-samples-1.0.0"
(cd build/plugins/count-samples-1.0.0 && sha256sum -c SHA256SUMS)
```

[La création des archives](cmd/pluginpack/) vérifie la version du cœur, le manifeste, les schémas, l’exemple, la cible de compilation et l’empreinte de l’exécutable. Chaque ZIP contient un seul sous-dossier nommé comme le plugin, avec le binaire, le manifeste, la version, les README anglais et français du dépôt, le guide SKILL.md, la licence et les éventuelles mentions de tiers. Aucun fichier de configuration utilisateur n’est inclus.

Pour une installation manuelle, vérifier la provenance et les empreintes, puis extraire uniquement l’archive de la plateforme voulue dans le dossier indiqué par `config paths`, sans écraser une installation existante. Utiliser `plugins doctor` et consulter `plugins info ID` avant toute approbation. La distribution reste locale.

### Développer avec le SDK Go

Le [SDK](sdk/go/README.fr.md) est un module Go indépendant utilisant la bibliothèque standard. Le cœur et les plugins du dépôt le référencent par un remplacement local dans leurs `go.mod`. Conserver le dossier `sdk/go` pour les compilations. Les exécutables distribués ne requièrent pas ses sources. Les commandes Go lancées à la racine ne parcourent pas les modules imbriqués.

```sh
(cd sdk/go && go test -race -count=1 ./... && go vet ./...)
```

### Protocole des exécutables

Pour la version `1.0`, le cœur lance un processus par demande autorisée. L’entrée standard contient un objet JSON UTF-8 terminé par une fin de ligne, puis est fermée. La sortie standard doit contenir un seul objet JSON. Exemple de requête et de réponse avec le plugin de comptage.

```json
{"protocol":"1.0","id":"count-samples","data":{"samples":[1,2,3]}}
```

```json
{"protocol":"1.0","id":"count-samples","result":{"count":3}}
```

Le cœur vérifie le protocole, l’identité et les schémas d’entrée et de sortie. Une erreur métier renvoie `error` avec deux chaînes `code` et `message` à la place de `result`. Avec le code `invalid_field`, les chaînes facultatives `field` (un chemin comme `theses[12].status_history[0].at`) et `rule` (un mot en snake_case) sont affichées après contrôle de leur forme. Un refus du schéma d’entrée indique l’emplacement et le mot-clé, par exemple `theses[].at (type)`, sans la valeur refusée. Un code de sortie non nul, une sortie invalide, une annulation ou un dépassement de limite entraînent un échec sans résultat. Le cœur ignore la sortie d’erreur du processus et masque les messages d’erreur du plugin. La requête complète est limitée à 256 Kio et la réponse à 1 Mio, avec un délai d’exécution de 10 secondes au plus, ou 60 secondes pour un plugin alimenté en [données de marché](#données-de-marché-pour-les-plugins). Les clés JSON dupliquées sont refusées.

### Données de marché pour les plugins

Un plugin peut demander au cœur des données de marché publiques au lieu de les recevoir de l’appelant. Il les déclare dans `data_requests` de son manifeste, et l’approbation couvre cette déclaration avec le reste du manifeste. L’exemple [count-candles](plugins/count-candles/README.fr.md) et le [scanner de ranges](#scanner-de-ranges) le font.

```json
"data_requests": {
  "universe": {"default_top": 50, "max": 100, "skip_assets": ["USDC", "DAI"]},
  "candles": {"timeframes": ["1h", "1d"], "default_days": 60, "max_days": 90},
  "tickers": true,
  "news": {"days": 14},
  "unlocks": {"days": 30}
}
```

- `universe` borne les instruments, `max` valant au plus 100.
- `candles` prend des périodes parmi `5m`, `1h`, `4h`, `1d` et `1d_okx`, sur 365 jours au plus. Au maximum, l’ensemble des séries reste sous 600 000 bougies.
- `tickers` ajoute pour chaque paire le dernier prix, les meilleurs prix acheteur et vendeur avec leurs quantités, et le volume sur 24 h.
- `news` ajoute les titres enregistrés qui citent chaque actif de base, lus en lecture seule dans la [base d’actualités](#analyse-des-actualités), sur les jours précédant `as_of` (90 au plus).
- `unlocks` ajoute les déblocages de tokens prévus dans les jours suivants, 180 au plus.

L’appelant choisit avec des champs d’entrée réservés, que le schéma d’entrée du plugin déclare :

- `instruments` : des paires Spot USDT ;
- `top` : les paires USDT actives les plus échangées sur 24 h, hors `skip_assets`. Sans `instruments`, la valeur par défaut est `default_top` ;
- `days` : la fenêtre de bougies ;
- `as_of` : l’instant de décision. Les fenêtres de bougies s’arrêtent à la dernière clôture à cet instant ou avant, comme `get_candles`. Tickers, états des instruments et classement restent actuels ;
- `offline` : lire seulement le magasin de données local. Il faut alors des instruments explicites.

Comment le cœur collecte :

- Avant de lancer le plugin, le cœur lit les bougies dans le [magasin de données local](#magasin-de-données-local), demande à OKX seulement les bougies confirmées manquantes, et les enregistre.
- Il écrit le tout dans `market.json`, en lecture seule et limité à 64 Mio, dans le dossier temporaire privé du plugin. La requête désigne ce fichier par `"market":"market.json"`.
- La collecte a lieu hors du verrou des plugins et hors du délai du plugin. Un tel plugin peut fixer `timeout_ms` jusqu’à 60 secondes, et la limite de processeur sous Linux suit ce délai.

Ce que reçoit le plugin :

- Les paires inconnues sont listées dans `unavailable`. Les bougies manquantes sont comptées, jamais interpolées.
- `news_checked` et `unlocks_checked` distinguent une liste vide d’une source non lue.
- Aucune clé, aucun solde ni aucun ordre n’est jamais transmis. `permissions` reste vide, et le plugin n’a besoin d’aucun réseau.
- Le [SDK Go](sdk/go/) lit le fichier avec `plugin.MainMarket`, et `plugintest.RunMarket` permet de le tester.

`okx-mcp plugins run` et `plugins test` collectent de la même façon. Ils acceptent `-data-dir`, `-news-db` et `-demo`. Les erreurs de collecte, comme une paire inconnue, s’affichent sous la forme `market data: …`. Les erreurs du plugin restent masquées.


### Scanner de ranges

[range-scanner](plugins/range-scanner/README.fr.md) s’appuie sur ces données pour classer les paires Spot USDT pour le trading en range. Par défaut, il examine les 40 paires les plus échangées, sans les stablecoins ni les actifs emballés, sur 60 jours de bougies 1h et 1d. Pour chaque paire, il indique :

- l’amplitude des mouvements et la tendance ;
- deux backtests : la grille de `grid_scan.py` (okx-trading), qui part d’USDT, et la stratégie T, qui part des coins et vend d’abord ;
- la liquidité à la taille d’ordre visée, mesurée comme `scan_spot_liquidity` ;
- les annonces de risque et les déblocages de tokens.

Il rend ensuite `passed` ou les motifs de rejet. Sur les mêmes bougies, sa grille donne les mêmes chiffres que `grid_scan.py`.

```sh
echo '{"top":40,"days":60}' | okx-mcp plugins run range-scanner -input -
```

## Créer un plugin Go

### Choisir d’où viennent les données

| Le plugin a besoin | À déclarer dans le manifeste | Fonction du SDK | Partir de | Le lancer avec |
|---|---|---|---|---|
| Seulement de ce que l’appelant envoie | rien | `plugin.Main` | [count-samples](plugins/count-samples/README.fr.md) | `run_plugin`, `plugins run` |
| De bougies, tickers, actualités ou déblocages publics | [`data_requests`](#données-de-marché-pour-les-plugins) | `plugin.MainMarket` | [count-candles](plugins/count-candles/README.fr.md) | `run_plugin`, `plugins run` |
| De suivre une paire dans la durée et de signaler des événements | `"capabilities": ["watch-detector"]`, et `"watch-indicators"` pour les indicateurs | `plugin.MainDetector` | [tier-ladder-detector](plugins/tier-ladder-detector/README.fr.md) | la [veille](#détecteurs-en-plugin) |

**Un plugin n’ouvre jamais les fichiers SQLite.** Le cœur les lit et transmet ce que déclare le manifeste : en l’approuvant, l’utilisateur sait donc exactement ce que voit le plugin. Le processus ne reçoit ni le chemin ni l’environnement pour les trouver. Il tourne avec les droits de l’utilisateur, donc rien de technique ne l’empêche de chercher : un plugin qui le fait rompt cette promesse, peut lire le journal d’ordres privé et tombe en panne au prochain changement de schéma. À la place :

- Bougies passées : `data_requests.candles`. Le cœur lit d’abord le magasin et le complète depuis OKX.
- Indicateurs : `watch-indicators` dans un détecteur. Ailleurs, les calculer à partir des bougies fournies.
- Mémoire entre deux appels : un détecteur rend un `state` de 16 Kio au plus, que le cœur conserve. Les autres plugins sont sans mémoire ; l’appelant leur passe ce qu’il faut.
- Données du compte, comme les ordres ou les exécutions : l’appelant les passe dans `data`, à partir d’un outil MCP ou d’un export.
- Autre chose dans le magasin : écrire un script qui [lit SQLite](#lire-sqlite-directement), ou ajouter la source à `data_requests` dans le [cœur](internal/marketdata/supply.go).

### Créer le module

Depuis la racine du dépôt, copier le [compteur fonctionnel](plugins/count-samples/README.fr.md) dans un nouveau module. L’exemple utilise Go 1.26, Bash, sed et sha256sum. Si `plugins/count-records` existe déjà, arrêter et choisir un autre identifiant.

```sh
(
  set -eu
  dst=plugins/count-records
  mkdir "$dst"
  for file in go.mod main.go main_test.go manifest.template.json VERSION README.md README.fr.md SKILL.md LICENSE
  do
    sed -e 's/count-samples/count-records/g' -e 's/Count Samples/Count Records/g' \
      "plugins/count-samples/$file" > "$dst/$file"
  done
)
```

La copie compte les éléments directs du tableau. Pour changer le calcul, modifier ensemble les fichiers suivants.

| Fichier | Rôle |
|---|---|
| `go.mod` et `VERSION` | Conserver la référence au [SDK local](sdk/go/README.fr.md). Donner au plugin sa propre version. |
| `main.go` | Définir les objets typés d’entrée et de sortie, valider les règles métier, puis passer l’identifiant exact et la fonction à `plugin.Main`. Réserver la sortie standard au protocole. |
| `main_test.go` | Tester une requête habituelle, l’entrée vide, les valeurs invalides et les seuils. Vérifier le protocole avec `plugintest.Check`. |
| `manifest.template.json` | Aligner l’identifiant, les schémas et l’exemple sur le code. Conserver les marqueurs de version, plateforme, exécutable et SHA-256 pour la compilation. |
| `README.md`, `README.fr.md` et `SKILL.md` | Décrire les unités, les limites, le résultat attendu et le déroulement de l’analyse. |
| `LICENSE` | Inclure les conditions applicables au code. Placer les mentions de tiers éventuelles dans `THIRD_PARTY_NOTICES.md`. Les scripts copient ces fichiers dans le paquet. |

Examiner les fichiers avant cet essai. Le bloc compile un cœur temporaire et approuve uniquement la copie locale dans une configuration temporaire. Sous Linux, l’exécution exige `/usr/bin/prlimit`.

```sh
(
  set -eu
  tmp=$(mktemp -d)
  trap 'rm -r -- "$tmp"' EXIT
  export OKX_CONFIG_DIR="$tmp/config" OKX_PLUGINS_DIR="$tmp/plugins"
  (cd plugins/count-records && go test -race ./... && go vet ./...)
  go build -o "$tmp/okx-mcp" ./cmd/okx-mcp
  scripts/build-plugin.sh count-records "$OKX_PLUGINS_DIR"
  "$tmp/okx-mcp" plugins list
  "$tmp/okx-mcp" plugins validate count-records
  "$tmp/okx-mcp" plugins enable count-records
  "$tmp/okx-mcp" plugins test count-records
  printf '%s\n' '{"samples":[1,null,[2,3]]}' | "$tmp/okx-mcp" plugins run count-records -input -
  "$tmp/okx-mcp" plugins disable count-records
)
```

Les deux requêtes renvoient `{"count":3}`. Seul le nouveau dossier source subsiste. Pour une installation durable, compiler le paquet dans le répertoire des plugins affiché par `config paths`, l’y valider et l’approuver, puis appeler `refresh_plugins` ou redémarrer le serveur. Le nouvel identifiant apparaît dans `list_plugins` sans recompilation du cœur.

### Créer un détecteur

Copier un détecteur de la même façon, puis remplacer ses règles dans `main.go`.

```sh
(
  set -eu
  dst=plugins/my-detector
  mkdir "$dst"
  for file in go.mod main.go main_test.go manifest.template.json VERSION README.md README.fr.md SKILL.md LICENSE
  do
    sed -e 's/tier-ladder-detector/my-detector/g' -e 's/Tier Ladder Detector/My Detector/g' \
      "plugins/tier-ladder-detector/$file" > "$dst/$file"
  done
)
```

Ce détecteur signale chaque clôture de 5 minutes au-dessus d’un prix. Il montre les trois éléments : des paramètres typés, les bougies pas encore lues, et l’état.

```go
package main

import (
	"encoding/json"
	"fmt"

	"github.com/atam84/okx-mcp/sdk/go"
)

type params struct {
	Above float64 `json:"above"`
}

type state struct {
	LastMS int64 `json:"last_ms"`
}

func detect(w plugin.Watch, p params) (plugin.DetectorOutput, error) {
	var out plugin.DetectorOutput
	if p.Above <= 0 {
		return out, plugin.Invalid("must_be_positive", "watch.params.above")
	}
	s := state{LastMS: w.SinceMS} // first pass: nothing before the previous one
	_ = json.Unmarshal(w.State, &s)
	for _, b := range w.M5[:len(w.M5)-1] { // the last candle is in progress
		if b.OpenMS <= s.LastMS {
			continue
		}
		s.LastMS = b.OpenMS
		if b.Close > p.Above {
			out.Events = append(out.Events, plugin.DetectorEvent{Kind: "close-above", Severity: plugin.Action,
				Message: fmt.Sprintf("%s closed at %g, above %g", w.Instrument, b.Close, p.Above), Key: fmt.Sprintf("close:%d", b.OpenMS)})
		}
	}
	if len(out.Events) > 10 { // the core refuses more
		out.Events = out.Events[len(out.Events)-10:]
	}
	raw, err := json.Marshal(s)
	msg := json.RawMessage(raw)
	out.State = &msg
	return out, err
}

func main() { plugin.MainDetector("my-detector", detect) }
```

Décrire les paramètres sous `watch.params` dans le schéma d’entrée : le cœur les vérifie à l’ajout de l’entrée. Adapter le schéma de sortie, l’`example` et les tests, compiler et approuver le paquet comme ci-dessus, puis l’ajouter à la veille :

```sh
okx-mcp watch add SOL-USDT -id my-test -detectors plugin:my-detector -params '{"my-detector":{"above":60}}'
okx-mcp watch once
```

## Créer un skill

Un skill décrit une procédure. Un plugin fournit le code exécutable. Un agent peut suivre un skill pour combiner plusieurs outils existants sans écrire de Go.

### Écrire un guide pour un agent

Rédiger `SKILL.md` en anglais pour partager le même guide avec les utilisateurs de toutes les langues. Placer ce fichier à côté du code du plugin avant compilation. Utiliser un fichier ordinaire UTF-8 de 64 Kio au plus. Consulter le guide du paquet via MCP avec `get_plugin_help`. La commande `plugins help ID` affiche la description du manifeste, l’exemple et les schémas. Pour fournir directement la procédure au client, utiliser son répertoire de skills, par exemple `.claude/skills/count-records/SKILL.md` pour un projet.

```markdown
---
name: count-records
description: Count the top-level items of a supplied JSON array.
---

1. Ask for the sample array. Never request credentials.
2. Find count-records in list_plugins and check get_plugin_schema.
3. If missing or disabled, report the status and stop.
4. Pass the supplied array to run_plugin. For the sample input, use
   {"id":"count-records","data":{"samples":[1,null,[2,3]]}}.
5. Report the actual count. The sample returns 3. A nested array counts once.
```

Le guide ne confère aucune autorisation. Pour une demande réelle, remplacer le tableau d’exemple par les données de l’utilisateur.

### Étendre le catalogue intégré

Ajouter un dossier ou un guide ne modifie pas `list_skills`. Privilégier `run_plugin` pour une nouvelle analyse. Si les clients existants ont aussi besoin d’un nouveau nom dans `run_skill`, renseigner le nom, les entrées, la sortie et l’exemple dans [skills.json](internal/mcpserver/skills.json). Fournir le plugin correspondant. Ajouter des [cas de référence](internal/mcpserver/testdata/skills/) pour l’exemple, une limite et un rejet. Mettre à jour les compteurs, les tests, l’aide et le [manifeste MCPB](packaging/mcpb/manifest.template.json), puis recompiler le cœur et tester les deux outils MCP.

## Modules locaux via MCP

Le serveur local fournit `list_skills` sans argument, même avec le cœur seul. La réponse conserve `configured` et les 13 entrées du [catalogue](internal/mcpserver/skills.json) avec nom, entrées, sortie et exemple JSON. Le serveur mobile n’expose aucun de ces outils.

Par défaut, `run_skill` recherche un plugin approuvé dont l’identifiant correspond exactement au nom du module. Installer les [paquets](#approbation-et-exécution-locales) souhaités, contrôler leur provenance, puis valider et approuver chaque identifiant localement. Exemple pour le bilan hebdomadaire déjà installé dans le répertoire des plugins.

```sh
okx-mcp plugins validate weekly-performance-digest
okx-mcp plugins enable weekly-performance-digest
okx-mcp plugins test weekly-performance-digest
```

Au démarrage ou après `refresh_plugins`, `configured` vaut vrai dès qu’au moins un des 13 noms est activé. Vérifier chaque statut dans `list_plugins` en cas d’installation partielle. Un autre plugin reste accessible uniquement par `run_plugin`. Les deux outils partagent la vérification du paquet et le verrou d’exécution. Une révocation bloque immédiatement l’appel même si le catalogue en mémoire est ancien. Un plugin manquant ou en échec renvoie une erreur. Les clients doivent traiter les résultats comme des données non fiables. Les programmes approuvés disposent des droits de l’utilisateur.

### Migrer une configuration existante

Retirer `-skills-dir` et sa valeur des arguments du serveur. Cette option est désormais refusée. Installer et approuver localement les plugins souhaités, redémarrer le serveur et vérifier `list_plugins`. Les 13 noms et les requêtes JSON de `run_skill` restent inchangés. Les anciennes commandes de collecte, de gestion de journaux sur disque et les autres traitements hors catalogue restent consultables dans [la révision antérieure](https://github.com/atam84/okx-mcp/tree/c8b5d7e4ac2ed1dbd2142aadef7ffd8e93575186).

### Contrat des analyses

Chaque appel attend `name` et `data` et renvoie `name` et `result`. Voici un exemple pour `run_skill` à partir de deux résultats fictifs.

```json
{
  "name": "weekly-performance-digest",
  "data": {
    "theses": [
      {"outcome": {"pnl_dollars": 10, "pnl_pct": 1}},
      {"outcome": {"pnl_dollars": -5, "pnl_pct": -0.5}}
    ]
  }
}
```

| Module d’analyse | Contenu de `data` | Résultat principal |
|---|---|---|
| `crypto-regime-analyzer` | Scores et disponibilité des composantes dans `components` | Score composite, couverture, régime. [Règles et arrondi](docs/AUDITS_PYTHON.md#aud-01--crypto-regime-analyzer) |
| `drawdown-circuit-breaker` | `theses`, `account_size`, `as_of`, éventuellement `config` | Pertes, séries et recommandation en UTC. [Seuils et précision](docs/AUDITS_PYTHON.md#aud-02--drawdown-circuit-breaker) |
| `position-sizer` | Instrument, capital, côté, entrée, lot et stop ou ATR | [Taille et risque estimé](docs/AUDITS_PYTHON.md#aud-03--position-sizer). Spot long ou swap linéaire USDT/USDC avec `contract_value` en unités de base. Minimum arrondi au lot supérieur, liquidation au stop incluse dans `NO_TRADE`. |
| `pre-trade-discipline-gate` | `candidates` et `as_of` | [Checklist hors ligne](docs/AUDITS_PYTHON.md#aud-04--pre-trade-discipline-gate). Symbole et date explicites, risques en chaînes décimales pour préserver la précision. Sans rapports externes, aucune décision `GO`. |
| `signal-postmortem` | `postmortems` avec source, catégorie, direction et `realized_returns.5d` en fraction | [Précision et rendements par source](docs/AUDITS_PYTHON.md#aud-05--signal-postmortem). Une observation incomplète entraîne un rejet. |
| `technical-analyst` | `daily_bars`, `direction` et `as_of` | [Diagnostic hebdomadaire](docs/AUDITS_PYTHON.md#aud-06--technical-analyst) sur 30 semaines consécutives au minimum, jusqu’au dimanche précédent. Dates `AAAA-MM-JJ` et OHLC cohérents. |
| `trade-performance-coach` | `record` avec `trade_id` ou `review_id`, objets `planned`, `actual` et `risk_plan` facultatifs | [Revue du processus](docs/AUDITS_PYTHON.md#aud-07--trade-performance-coach), risque en unités R et indicateurs booléens |
| `trader-memory-core` | `thesis` selon le [schéma local](skills/trader-memory-core/schemas/thesis.schema.json) | [Validation sans sauvegarde](docs/AUDITS_PYTHON.md#aud-08--trader-memory-core), historique complet depuis `IDEA` et horodatages avec fuseau |
| `weekly-performance-digest` | `theses` clôturées de la semaine, avec `outcome.pnl_dollars` cumulé | [Bilan par devise](docs/AUDITS_PYTHON.md#aud-09--weekly-performance-digest). Les agrégats `MIXED` sont sans conversion. |

Pour `drawdown-circuit-breaker`, fournir un capital positif et une date ou un horodatage ISO explicite. Une date seule se termine à la fin du jour UTC. Chaque thèse a un `thesis_id` unique, un `ticker`, un `status` et un `status_history` cohérent. Les montants réalisés et le capital doivent être exprimés dans la même devise. La comparaison inclut le seuil exact avant tout arrondi au centime. Les réglages de `config` sont positifs et `losing_streak_n` est un entier. Voir les [exemples et rejets](internal/mcpserver/testdata/skills/drawdown-circuit-breaker.json).

| Module de recherche | Contenu de `data` | Résultat principal |
|---|---|---|
| `backtest-expert` | Statistiques de backtest crypto, taux en pourcentage | [Score et coûts simulés](docs/AUDITS_PYTHON.md#aud-10--backtest-expert). `avg_holding_hours` obligatoire pour un perpétuel, `costs_included` évite la double déduction. |
| `residual-edge-analyzer` | Rendements alignés dans `strategy_returns`, `factor_columns` et `factor_names` | [Régression et diagnostics résiduels](docs/AUDITS_PYTHON.md#aud-11--residual-edge-analyzer), 1 à 10 facteurs distincts et au moins deux observations de plus que de facteurs |
| `strategy-pivot-designer` | `history` avec identifiant et itérations évaluées | [Stagnation et trajectoire](docs/AUDITS_PYTHON.md#aud-12--strategy-pivot-designer). Dès la deuxième itération, facteur de profit indisponible en revue sauf `NO_LOSSES`. |
| `trade-hypothesis-ideator` | Objectif crypto, contexte, contraintes, éventuellement `hypotheses` | [Observations et classement](docs/AUDITS_PYTHON.md#aud-13--trade-hypothesis-ideator) de 1 à 5 fiches à identifiants distincts si fournies. Les ex æquo conservent l’ordre initial. |

Chaque module expose la fonction décrite dans ce tableau. Aucun appel ne transmet d’ordre. `run_skill` utilise le même contrôle d’approbation et les mêmes limites de taille et de durée que `run_plugin`.

## Frais du compte

`get_fee_rates` lit le niveau de frais du compte pour une paire Spot telle que `BTC-USDT` ou un perpétuel linéaire tel que `BTC-USDT-SWAP`. Les taux sont des coûts en points de base : positifs pour une commission, négatifs pour une ristourne. `applicable_scope` désigne le taux qui s’applique à l’instrument : son groupe de frais quand OKX l’indique, sinon le taux de sa devise de cotation ou de marge. `round_trip_taker_bps` double ce coût taker et sert de point de départ pour `cost_bps` dans un plan ; ajouter l’écart et le glissement attendus. Le résultat est conservé 24 heures.

```json
{"instrument": "BTC-USDT"}
```

## Levier isolé des perpétuels

`get_leverage` consulte le réglage d’un perpétuel linéaire USDT ou USDC en marge isolée.
Le serveur prend en charge les comptes en mode Futures ou marge multidevise.
Indiquez `net` en mode net, `long` ou `short` en mode long/short.

```json
{"instrument":"BTC-USDT-SWAP","position_side":"net"}
```

Le résultat distingue la valeur actuelle, le maximum de l’instrument, le plafond local et
l’environnement (`demo` ou `live`). Par défaut, le plafond local est nul et le serveur
n’expose pas `set_leverage`. L’activation exige à la fois le trading et l’option de lancement
`-max-leverage N` avec un entier strictement positif. Le plafond des ordres en USDT reste indépendant.
La configuration MCPB par défaut laisse cette modification désactivée.

Avant une modification, faites confirmer par l’utilisateur l’environnement, le contrat, le côté,
le levier actuel et la cible. `set_leverage` reprend `instrument` et `position_side`, puis attend
`environment`, `expected_leverage` (texte), `leverage` (entier positif) et `confirmed` (booléen).
Le serveur vérifie à nouveau les permissions de la clé et la valeur courante. Il refuse une
cible dépassant l’un des deux plafonds. OKX peut appliquer des restrictions supplémentaires.
Une cible déjà en place ne déclenche aucune écriture.

Le serveur relit le réglage après la réponse. Un autre client peut modifier le levier entre les
lectures. Si le résultat reste incertain, vérifiez-le avec `get_leverage` avant toute autre action.
Les tests d’écriture utilisent uniquement des réponses simulées.

Références OKX · [Consultation](https://www.okx.com/docs-v5/en/#trading-account-rest-api-get-leverage) · [Modification](https://www.okx.com/docs-v5/en/#trading-account-rest-api-set-leverage)

## Intérêt ouvert des contrats

L’outil MCP `get_open_interest` interroge les données publiques d’un perpétuel (`SWAP`) ou
d’un contrat à échéance (`FUTURES`, suffixe AAMMJJ). Il fonctionne sans clé API.
Les paires Spot et les options sont exclues de cet outil.

```json
{"instrument":"BTC-USDT-SWAP","period":"1h","limit":24}
```

- `period` vaut `5m` par défaut. Autres choix possibles · `15m`, `30m`, `1h`, `2h`, `4h`, `1d` (jour UTC).
- `limit` demande de 0 à 100 observations historiques, 12 par défaut. Zéro récupère uniquement le relevé courant.
- `current` et chaque point de `history` donnent l’heure UTC, le nombre de contrats, la quantité de crypto indiquée par `coin` et la valeur en USD. L’historique est trié du plus ancien au plus récent.
- `history_complete` vérifie le nombre et l’espacement des points historiques. Le relevé courant est indépendant. Aucune lacune n’est interpolée.
- `change_contracts` compare le relevé courant au plus ancien point reçu. `change_pct` exprime cette variation en pourcentage, arrondie à huit décimales. Il est absent si la base vaut zéro. Sans historique, les deux variations sont absentes.

Les deux lectures utilisent le [relevé courant OKX](https://www.okx.com/docs-v5/en/#public-data-rest-api-get-open-interest)
et l’[historique des contrats OKX](https://www.okx.com/docs-v5/en/#trading-statistics-rest-api-get-contract-open-interest-history).
Une erreur de lecture remonte au client MCP.

## Taux de financement des perpétuels

L’outil MCP `get_funding_rate` lit les données publiques d’un perpétuel `SWAP`, sans clé
ni accès au solde du compte de financement. Les futures à échéance et les paires Spot sont exclus.

```json
{"instrument":"BTC-USDT-SWAP","limit":3}
```

La [prévision publiée par OKX](https://www.okx.com/docs-v5/en/#public-data-rest-api-get-funding-rate)
à l’instant `as_of` s’applique à l’échéance `funding_at`. Le champ facultatif
`following_funding_at` désigne l’échéance suivante. L’intervalle entre règlements peut varier.
L’outil refuse une prévision dont l’échéance est déjà passée.

`limit` demande de 0 à 400 règlements passés, 12 par défaut. Zéro évite la lecture de
l’[historique OKX](https://www.okx.com/docs-v5/en/#public-data-rest-api-get-funding-rate-history).
Les lignes de `history` sont triées par date UTC croissante. Chacune sépare la prévision
`forecast_rate` du taux appliqué `realized_rate`. Un taux absent reste omis.

Les taux sont des fractions décimales signées sous forme de texte. Ainsi, `-0.0001`
correspond à −0,01 %. Les heures de règlement sont en UTC.

## Carnet Spot et WebSocket

Pour obtenir le carnet à un instant donné, utiliser l’outil MCP `get_order_book`. Pour suivre chaque
mise à jour, utiliser la commande `books` dans le terminal. Les deux utilisent le
[canal public OKX `books`](https://www.okx.com/docs-v5/en/#order-book-trading-market-data-ws-order-book-channel)
pour les paires Spot cotées en USDT. Aucun accès au compte ni passage d’ordre.

### Consulter le carnet via MCP

> Affiche les 20 meilleurs niveaux d’achat et de vente de BTC-USDT après 10 mises à jour. Précise l’heure UTC et signale toute resynchronisation.

```json
{
  "instrument": "BTC-USDT",
  "depth": 20,
  "updates": 10
}
```

| Paramètre | Effet |
|---|---|
| `instrument` | Paire Spot USDT obligatoire. |
| `depth` | Nombre maximal de niveaux affichés de chaque côté, de 1 à 400. Par défaut, 10. |
| `updates` | Nombre de messages incrémentaux à attendre après le dernier instantané, de 0 à 50. Par défaut, 0 renvoie l’instantané. L’appel MCP est limité à 20 secondes. |
| `offline` | Par défaut, `false`. Avec `true`, omettre `updates` pour rejouer la dernière capture locale de la paire sans connexion. |

La réponse contient `offline` et `book`. Les achats (`bids`) sont triés par prix décroissant et les ventes
(`asks`) par prix croissant. Dans chaque niveau, `price` est en USDT et `quantity` en unités de l’actif.
Les horodatages UTC `observed_at` et `received_at` indiquent la génération chez OKX et la réception locale.
`sequence` désigne le dernier message, `updates` le nombre de mises à jour depuis le dernier instantané et
`resyncs` le nombre d’instantanés de remplacement.

Après un appel en direct réussi à `get_order_book` ou `analyze_order_book`, le serveur remplace la dernière capture de cette paire et de cet
environnement. Par défaut sous Linux, le fichier se trouve dans
`~/.cache/okx-mcp/books/live/BTC-USDT.jsonl`. Définir `OKX_BOOKS_DIR` pour changer le dossier parent de
`live/` et `demo/`. Le serveur enregistre le flux complet reçu, même si l’affichage est limité à cinq niveaux.
Pour relire la dernière capture, envoyer par exemple les arguments suivants.

```json
{"instrument": "BTC-USDT", "depth": 5, "offline": true}
```

Une relecture conserve les heures d’origine. Une capture absente ou invalide provoque une erreur.
Un appel en direct qui échoue ne renvoie jamais le carnet sauvegardé.

### Suivre et enregistrer les mises à jour dans le terminal

Depuis la racine du projet, après compilation, la première commande affiche un instantané puis dix mises
à jour. La seconde reconstruit les mêmes états hors ligne à partir du fichier créé.

```bash
./okx-mcp books -instrument BTC-USDT -depth 5 -updates 10 -record btc-books.jsonl
./okx-mcp books -instrument BTC-USDT -depth 5 -replay btc-books.jsonl
```

Sans `-updates`, le suivi reste actif jusqu’à Ctrl+C ou jusqu’à la fin du fichier en relecture.
Utiliser `-updates 0` pour le seul instantané. Chaque ligne de sortie JSON représente un état validé.
Le fichier créé avec `-record` conserve les événements reçus et leur heure de réception. Choisir un nom
de fichier libre, le programme refuse tout écrasement. Un enregistrement continu peut grossir sans limite.
Utiliser `-demo` à la capture et à la relecture pour le flux de démonstration.

### Contrôles de continuité

Une mise à jour remplace la quantité d’un niveau ou le supprime si elle vaut zéro. Le numéro précédent
doit correspondre au dernier identifiant reçu. Une rupture de séquence, une déconnexion ou un carnet
croisé invalide le carnet courant. Le programme suspend la publication, tente de se reconnecter et attend
un nouvel instantané. Après trois tentatives de reconnexion infructueuses consécutives, il signale une erreur.
Les messages de plus de 15 secondes ou en avance de plus de 2 secondes sont refusés à la réception.
La relecture applique les mêmes contrôles avec l’heure enregistrée et s’arrête sur une anomalie.

## Profondeur et glissement

L’outil MCP `analyze_order_book` simule un achat et une vente **indépendants sur le même carnet Spot**.
Il utilise jusqu’à 400 niveaux par côté, sans clé API ni transmission d’ordre. Dans le client MCP, on peut par exemple demander

> Sur BTC-USDT, simule 500 USDT à l’achat puis séparément à la vente. Indique la profondeur à 5 points de base, le prix moyen, le glissement et le montant que le carnet ne couvre pas.

```json
{
  "instrument": "BTC-USDT",
  "size_usdt": "500",
  "band_bps": "5",
  "updates": 10
}
```

Fournir une paire Spot USDT et **une seule taille** sous forme de chaîne décimale positive.

| Paramètre | Interprétation |
|---|---|
| `size_usdt` | Budget à dépenser à l’achat et produit brut à obtenir à la vente. Les quantités de crypto peuvent différer. |
| `quantity` | Quantité d’actif à acheter ou à vendre dans chaque simulation, par exemple `"0.01"` pour 0,01 BTC. |
| `band_bps` | Distance maximale au milieu du carnet pour la profondeur. Par défaut 5 pb (0,05 %). Valeur strictement comprise entre 0 et 10 000. |
| `updates` | En direct, attendre de 0 à 50 mises à jour après l’instantané, 10 par défaut. Délai maximal de 20 secondes. |
| `offline` | Avec `true`, omettre `updates`. Relire la dernière capture MCP de cette paire dans le même environnement. |

Pour comparer plusieurs tailles sur un carnet identique, réaliser une première capture puis envoyer les
autres demandes hors ligne. Vérifier que `analysis.sequence` et `analysis.observed_at` restent identiques.

```json
{"instrument": "BTC-USDT", "quantity": "0.01", "offline": true}
```

### Lire les estimations

L’achat (`analysis.buy`) consomme les offres de vente par prix croissant. La vente (`analysis.sell`)
consomme les offres d’achat par prix décroissant. Le dernier niveau peut être consommé en partie.

| Résultat par côté | Signification |
|---|---|
| `depth_usdt` | Somme des prix multipliés par les quantités dans la bande, bornes incluses. Si `band_truncated` vaut `true`, les 400 niveaux s’arrêtent à l’intérieur de la bande et le montant est un minimum observable. |
| `visible_levels`, `visible_usdt` | Nombre de niveaux reçus et valeur cumulée sur tout le côté du carnet. La simulation peut dépasser la bande de profondeur. |
| `complete`, `unfilled_size` | Si le carnet est insuffisant, `complete` vaut `false`. Le reliquat est exprimé dans `analysis.size_unit` (`usdt` ou `base`). |
| `filled_quantity`, `filled_usdt` | Quantité de crypto et montant brut réellement couverts par les niveaux simulés. |
| `levels_used`, `best_price`, `worst_price` | Nombre de niveaux consommés, meilleur prix et dernier prix utilisé. |
| `average_price`, `slippage_bps` | Prix moyen pondéré de la partie couverte et écart défavorable en points de base par rapport au meilleur prix du côté consommé. |

Par exemple, pour acheter 3 unités quand 1 unité est disponible à 101 USDT et 3 à 104 USDT,
la simulation consomme 1 unité à 101 et 2 à 104. Elle donne 309 USDT au total, soit **103 USDT par
unité** et environ **198,02 pb** de glissement par rapport à 101. Si la taille dépasse le carnet,
le prix moyen porte uniquement sur la quantité couverte. Le calcul ignore les frais, les pas de marché,
la latence, les annulations et les soldes du compte. Il ne garantit aucune exécution.

### Stabilité de l’écart

`analysis.spread` mesure l’écart achat-vente en points de base par rapport au milieu du carnet.
`current_bps`, `min_bps`, `max_bps` et `observations` décrivent les messages reçus depuis le
dernier instantané. Une resynchronisation réinitialise ces statistiques.

Le calcul de `p95_30m_bps` retient le dernier relevé de chaque seconde UTC terminée, d’après
l’heure du carnet chez OKX. Il faut une observation pour chacune des 1 800 dernières secondes.
Une fenêtre incomplète donne `null` et `sampled_seconds` indique la couverture. Une capture MCP
ponctuelle est trop courte pour calculer cette statistique.

Pour analyser une période longue, enregistrer le flux en continu dans le terminal. Laisser tourner
la première commande un peu plus de 30 minutes puis l’arrêter avec Ctrl+C. La seconde commande
relit le fichier hors ligne et produit un seul rapport sur le dernier état, à 500 USDT et 5 pb.
La redirection de la première commande évite d’afficher les mises à jour sous Linux et macOS.

```bash
./okx-mcp books -instrument BTC-USDT -record btc-30min.jsonl > /dev/null
./okx-mcp books -instrument BTC-USDT -replay btc-30min.jsonl -analyze-usdt 500
```

Le rapport utilise tous les niveaux enregistrés, quel que soit le réglage d’affichage `-depth`.
Une seconde sans observation reste manquante. Le programme ne prolonge pas artificiellement le dernier prix.

## Bougies OHLCV Spot

L’outil MCP `get_candles` renvoie les bougies clôturées d’une paire Spot cotée en USDT, sans clé API.
Il utilise l’[historique public OKX](https://www.okx.com/docs-v5/en/#order-book-trading-market-data-get-candlesticks-history)
et conserve localement les données confirmées. Depuis un client MCP connecté au binaire de cette branche, demander par exemple

> Récupère les 20 dernières bougies clôturées de BTC-USDT sur 1 min, 5 min et 1 h. Indique l’heure de la dernière clôture pour chaque période et signale les lacunes.

### Paramètres de get_candles

```json
{
  "instrument": "BTC-USDT",
  "timeframes": ["1m", "5m", "1h"],
  "limit": 20,
  "as_of": "2026-12-18T23:27:19Z",
  "offline": false
}
```

| Paramètre | Utilisation |
|---|---|
| `instrument` | Seul champ obligatoire. Une paire Spot telle que `BTC-USDT`. |
| `timeframes` | Une à six périodes distinctes parmi `1m`, `5m`, `1h`, `4h`, `1d` et `1d_okx`. Par défaut, les trois périodes de l’exemple. `1d` couvre un jour UTC, de 00:00 à 00:00 (barre OKX `1Dutc`). `1d_okx` est la bougie quotidienne par défaut d’OKX, close à 16:00 UTC (minuit à Hong Kong). Chaque série quotidienne indique `daily_close_utc`, et chaque période a son propre dossier de cache. |
| `limit` | Nombre de périodes attendues **par série**, de 1 à 600. Par défaut, 20. |
| `as_of` | Heure de référence commune au format RFC 3339 avec fuseau. Par défaut, début de l’appel. Les dates futures sont refusées. |
| `offline` | Avec `true`, lire uniquement les fichiers locaux. Par défaut, compléter les données manquantes depuis OKX. |

### Lire les séries sans utiliser de données futures

Chaque série couvre les ouvertures comprises entre `start` inclus et `end` exclu. Les heures sont en UTC.
Pour l’exemple ci-dessus, la dernière clôture admissible tombe à **23 h 27** en 1 min, **23 h 25**
en 5 min et **23 h 00** en 1 h. Une bougie doit être confirmée par OKX et avoir clôturé au plus tard
à `as_of`. Cette règle vaut aussi en relecture locale. Pour rejouer plusieurs décisions historiques,
recalculer la fenêtre à l’heure de chaque décision.

Dans `series[].candles`, les bougies sont triées de la plus ancienne à la plus récente.
Chaque ligne donne `open_time`, `close_time`, `open`, `high`, `low`, `close`, le volume en unités
de l’actif (`volume`), le montant échangé en USDT (`volume_usdt`) et `confirmed: true`.
Les prix et les volumes restent des chaînes décimales.

Si `complete` vaut `false`, consulter `missing_open_times` dans chaque série. Les créneaux manquants
restent vides, sans interpolation ni remplacement par une bougie plus ancienne. Les doublons identiques
sont dédupliqués. Deux valeurs différentes pour une même ouverture provoquent une erreur.

### Relire une fenêtre hors ligne

1. Appeler `get_candles` avec le réseau disponible et conserver le champ `as_of` de la réponse.
2. Reprendre la même paire, les mêmes périodes, la même limite et cet horodatage avec `offline` à `true`.
3. Vérifier `complete`. Une archive vide renvoie la liste des créneaux manquants sans requête réseau.

Le serveur lit d’abord le [magasin de données local](#magasin-de-données-local) et ne demande à OKX que
les créneaux manquants. `fetched_candles` donne leur nombre pour chaque série : 0 signifie qu’aucune requête
n’a été faite. Les modes démo et réel ont des fichiers distincts. Les bougies ne permettent pas de
reconstituer la file d’attente du carnet.

## Magasin de données local

okx-mcp conserve les données de marché publiques dans un fichier SQLite par environnement, `live.db`
ou `demo.db`, dans `-data-dir`, `OKX_DATA_DIR` ou `~/.local/share/okx-mcp/data`. Le dossier est créé
en 0700 et les fichiers en 0600. Aucune clé n’y est enregistrée. Le même fichier contient le
[journal d’ordres](#journal-dordres-et-résultats-par-stratégie) et l’[historique de valeur](#valeur-et-argent-mis) :
ce sont des données privées du compte, rangées sous une empreinte de compte, jamais purgées ni envoyées ailleurs.
Il contient aussi la [liste de surveillance et ses événements](#liste-de-surveillance-et-événements).

- **Lecture traversante.** `get_candles`, `get_spot_indicators`, `get_spot_levels` et `analyze_spot_regime`
  lisent le magasin, ne demandent à OKX que les bougies clôturées manquantes et les y écrivent.
  Un second appel identique ne fait aucune requête. Plusieurs serveurs peuvent partager le magasin.
- **Bougies immuables.** Seules les bougies confirmées sont conservées. Si OKX renvoie plus tard une
  autre valeur, la bougie enregistrée est gardée, l’appel échoue et le conflit est noté pour contrôle.
- **Ancien cache.** Les fichiers JSON par jour de `~/.cache/okx-mcp/candles` (`OKX_CANDLES_DIR`) sont
  importés une fois par paire et par période, au premier usage. Ils sont seulement lus ; les fichiers
  invalides sont ignorés et listés.
- **Schéma.** Le fichier porte sa version de schéma. Avant une montée de version, okx-mcp copie le
  fichier en `live.db.schema-N.bak` ; un binaire plus ancien refuse un schéma plus récent. Pour revenir
  en arrière, arrêter tous les processus okx-mcp et remettre la copie à sa place.

`okx-mcp config paths` affiche le magasin de l’environnement choisi. La commande `data` l’entretient
sans clé ; ajouter `-demo` pour le magasin de démonstration.

```sh
okx-mcp data stats                       # séries, nombre de bougies, trous, conflits, taille
okx-mcp data import                      # importer tout de suite l’ancien cache JSON (rejouable)
okx-mcp data backfill -instrument SOL-USDT,ETH-USDT -timeframe 1h,1d_okx -days 365
okx-mcp data verify                      # intégrité, trous, conflits ; code de sortie 1 en cas de problème
okx-mcp data export -instrument SOL-USDT -timeframe 1h -since 2026-12-01 -format csv -out sol.csv
okx-mcp data prune                       # 1m 30 jours, 5m 180 jours, 1h deux ans, tickers 7 jours
okx-mcp data vacuum
```

`backfill` ne demande à OKX que les bougies clôturées manquantes de la fenêtre et ne modifie jamais
une bougie enregistrée. Les créneaux qu’OKX ne fournit pas, par exemple avant la cotation, restent
manquants. `export` n’écrase jamais un fichier et le crée en 0600. `prune` ne supprime que ce que
nomme `-retention` ; les bougies 4h et quotidiennes sont gardées par défaut. Les fichiers de l’ancien
cache ignorés à l’import sont listés par `stats` et `verify` sans faire échouer la vérification : leurs
bougies peuvent être redemandées.

### Lire SQLite directement

Pour un rapport ou un script personnel, préférer `okx-mcp data export`, `indicators export`, `journal show` ou les outils MCP : ils continuent de marcher quand le schéma change. S’ils ne suffisent pas, ouvrir le fichier **en lecture seule**.

```sh
db="$HOME/.local/share/okx-mcp/data/live.db"
sqlite3 -readonly "$db" "PRAGMA user_version"
sqlite3 -readonly -header -column "$db" "
  SELECT datetime(c.open_ms/1000, 'unixepoch') AS open_utc, c.close, round(i.rsi_14, 1) AS rsi, round(i.volume_ratio_20, 2) AS volume
  FROM candles c JOIN indicators i USING (inst, tf, open_ms)
  WHERE c.inst = 'SOL-USDT' AND c.tf = '1h'
  ORDER BY c.open_ms DESC LIMIT 5"
```

```python
import os, sqlite3
path = os.path.expanduser("~/.local/share/okx-mcp/data/live.db")
db = sqlite3.connect(f"file:{path}?mode=ro", uri=True, timeout=10)
if db.execute("PRAGMA user_version").fetchone()[0] != 7:
    raise SystemExit("unexpected schema: check this script against CHANGELOG.md")
rows = db.execute("""SELECT open_ms, CAST(close AS REAL) FROM candles
                     WHERE inst = ? AND tf = ? ORDER BY open_ms DESC LIMIT 200""", ("SOL-USDT", "1h")).fetchall()
db.close()
print(len(rows), rows[0])
```

| Tables | Contenu | Privé |
|---|---|---|
| `candles`, `indicators`, `tickers` | Bougies clôturées, leurs indicateurs, instantanés de prix. Clé : `inst`, `tf`, `open_ms` | non |
| `candle_conflicts`, `legacy_imports`, `meta` | Contrôle du magasin, bail et état du démon | non |
| `watch_entries`, `watch_events`, `watch_changes`, `watch_fired`, `watch_state` | Liste de surveillance, événements, journal des modifications, dédoublonnage, états des détecteurs | votre liste et vos notes |
| `journal_orders`, `journal_events`, `journal_fills`, `journal_labels` | Journal d’ordres | **oui** |
| `equity_snapshots`, `equity_baselines`, `cash_flows` | Valeur du compte et argent mis | **oui** |

- **Ne jamais écrire.** okx-mcp s’appuie sur des règles que le fichier n’impose pas, comme des bougies qui ne changent jamais ou une ligne de journal écrite avant l’ordre. Passer par les commandes pour toute modification.
- **Unités.** Les heures sont en millisecondes UTC et désignent l’ouverture de la bougie. Les prix et les quantités sont du texte, pour rester exacts : utiliser `CAST(... AS REAL)` pour calculer. Les indicateurs sont des nombres.
- **Versions.** Les tables ne sont pas une interface stable : vérifier `PRAGMA user_version` (7 depuis la 1.4.0-beta) et lire `CHANGELOG.md` avant une mise à niveau. Dans `indicators`, `version` désigne les formules.
- **Fichier en service.** Lire pendant que le serveur et le démon écrivent est sans danger. Garder des requêtes courtes et ne pas utiliser `immutable=1`. Les dernières écritures sont dans `live.db-wal` : pour copier le magasin, utiliser `sqlite3 -readonly "$db" ".backup copie.db"`, pas `cp`.
- **Confidentialité.** Le fichier contient vos ordres et la valeur du compte. Ne pas le partager, ni aucune copie.

La base d’actualités suit les mêmes règles : `revisions` contient les titres, qui sont du texte non fiable et peuvent avoir plusieurs révisions par `source` et `url` (la plus récente en `available_ms` compte), `prices` les clôtures par minute, et `unlocks` le calendrier une fois importé.

### Démon de collecte

`okx-mcp daemon` alimente le magasin pour que les outils répondent avec les données locales. Il ne
charge aucune clé et ne peut envoyer aucun ordre : il lit seulement les bougies, les tickers et les
actualités publics.

```sh
okx-mcp daemon -instruments BTC-USDT,ETH-USDT,SOL-USDT -timeframes 5m,1h,1d_okx
okx-mcp daemon status
```

À chaque passage, toutes les `-interval` (1 minute par défaut), le démon complète les 600 dernières
périodes clôturées de chaque paire et période, calcule leurs [indicateurs](#indicateurs-conservés), enregistre un instantané de ticker par paire à partir
d’une seule requête et, toutes les `-news-interval` (15 minutes, 0 pour désactiver), synchronise les
actualités publiques dans la base d’actualités. Toutes les `-watch-interval` (5 minutes, 0 pour désactiver),
il fait un passage de la [liste de surveillance](#liste-de-surveillance-et-événements) et journalise les
événements enregistrés. La rétention s’applique toutes les heures. Les requêtes
sont espacées de 220 ms. Après trois requêtes de suite sans aucune réponse d’OKX, le reste du passage est sauté et le passage suivant réessaie. Un seul démon tourne par magasin : il détient un bail renouvelé à chaque
passage, un second démon refuse donc de démarrer, et un démon arrêté est remplacé dès l’expiration de
son bail (trois intervalles, deux minutes au moins). `daemon status` et `data stats` affichent le bail
et le dernier passage de chaque collecteur avec ses erreurs. `-once` fait un seul passage pour un
planificateur et sort en erreur si un collecteur a échoué. Les serveurs fonctionnent aussi sans démon.
Les avoirs, les ordres et les exécutions ne sont pas encore collectés.

## Régime de marché Spot

L’outil MCP `analyze_spot_regime` classe une paire Spot contre USDT à un instant donné.
Il utilise les [bougies clôturées](#bougies-ohlcv-spot) de la paire et de BTC-USDT.
Il fonctionne sans clé, ne lit aucun solde et ne transmet aucun ordre.

Pour rejouer la décision du 18 décembre 2026 à 23 h UTC, utilisez ces arguments.

```json
{"instrument":"ETH-USDT","as_of":"2026-12-18T23:00:00Z"}
```

Seul `instrument` est obligatoire. Sans `as_of`, le serveur fixe l’heure au début de l’appel.
Le premier appel complète l’historique local avec les données publiques. Pour vérifier le résultat
sans réseau, répétez l’appel avec le même `as_of` et `"offline":true`. La production et la démo
utilisent des répertoires distincts. Une date future est refusée.

### Interpréter le résultat

`regime` donne le classement final. Lorsque `abstain` vaut `true`, la simulation doit bloquer
toute nouvelle entrée. Les motifs figurent dans `reasons`. Chaque élément de `markets` détaille
le classement de la paire concernée et les contrôles effectués (`checks`), du plus ancien au plus récent.

| Régime | Conditions |
|---|---|
| `uptrend` | EMA 20 au-dessus de l’EMA 50, variation de l’EMA 20 positive sur trois heures et clôture de 5 min au-dessus du VWAP |
| `downtrend` | EMA 20 sous l’EMA 50, variation négative et clôture de 5 min sous le VWAP |
| `neutral` | Direction non confirmée, données insuffisantes, désaccord avec BTC ou choc sur la clôture précédente |
| `shock` | Incident signalé ou dépassement d’un seuil sur la dernière observation. Ce contrôle est prioritaire |

La direction doit être identique aux **deux dernières clôtures de 5 min**. Pour une autre paire
que BTC-USDT, BTC doit aussi confirmer la même direction. Un BTC neutre entraîne l’abstention.
`abstain: false` indique uniquement que ce filtre est satisfait. Les contrôles de liquidité,
de budget et de risque restent séparés. L’outil ne modifie pas les commandes de trading.

Chaque contrôle utilise les 100 dernières clôtures horaires disponibles à cet instant.
L’EMA démarre à la moyenne simple des 20 ou 50 premières clôtures, puis applique le coefficient
`2 / (période + 1)`. `ema20_change_3h` mesure la différence signée avec l’EMA 20 trois heures plus tôt.
À 23 h 00, le contrôle de 22 h 55 s’arrête à la clôture horaire de 22 h 00. Celui de 23 h 00 peut
utiliser la nouvelle clôture. L’ensemble demande donc 100 ou 101 bougies horaires selon l’heure.

Le VWAP glissant divise le volume total en USDT par la quantité totale échangée sur les 12 dernières
bougies de 5 min. Il faut 13 bougies pour les deux contrôles. Un trou dans l’historique
(`missing_5m`, `missing_1h`) ou un volume inutilisable (`invalid_volume`) bloque la confirmation.
Une erreur de lecture du cache ou de l’API interrompt l’analyse.

### Tester les chocs

Les seuils sont expérimentaux. `parameters` reprend les options appliquées. Les mesures externes
doivent correspondre à l’instant de décision. L’outil ne mesure lui-même ni l’écart ni la latence.

| Paramètre | Comportement |
|---|---|
| `max_range_bps` | Seuil de 200 points de base par défaut, choisi pour la simulation. L’amplitude de chaque bougie de 5 min vaut `10000 × (haut − bas) / ouverture`. |
| `incident` | Avec `true`, renvoie immédiatement `shock` sans charger les bougies. |
| `spread_bps`, `max_spread_bps` | Si l’écart est fourni, le comparer au seuil de 2 points de base par défaut. |
| `latency_ms`, `max_latency_ms` | Fournir ensemble la mesure et le seuil en millisecondes entières, ou omettre les deux. |

Les valeurs en points de base sont des chaînes décimales positives ou nulles. L’égalité avec un seuil
est admise. Un dépassement de l’amplitude sur la dernière clôture de la paire ou de BTC déclenche
`shock`. Un dépassement sur l’avant-dernière clôture impose d’attendre deux clôtures sans choc.
Pour tester une interruption sans accès réseau, appelez l’outil avec `{"instrument":"BTC-USDT","incident":true}`.

## Hausses et baisses Spot

L’outil MCP `get_spot_movers` classe les paires Spot USDT actives sur les 24 heures glissantes
de chaque relevé. Il lit les instruments et les tickers publics en deux requêtes groupées.

```json
{"limit":5,"min_volume_24h_usdt":"100000"}
```

Le seuil de volume est inclusif et vaut zéro par défaut. `limit` s’applique séparément aux
hausses et aux baisses, de 1 à 50, avec 10 par défaut. Le tri utilise la variation exacte
`100 × (last / open_24h − 1)` et départage les égalités par identifiant croissant.
Les cours stables sont comptés dans `unchanged`. Les compteurs `excluded` expliquent les
exclusions, y compris les données anciennes et les cotations de moins de 24 h lorsque leur
date est fournie. Chaque ligne porte son horodatage UTC. Les mêmes tolérances temporelles
que pour le scanner de liquidité s’appliquent.

## Scanner périodique Spot

La commande `scan` surveille de 1 à 100 paires avec les [filtres de liquidité](#scanner-de-liquidité-spot).
Elle utilise les données publiques, sans charger les clés du compte.

```bash
./okx-mcp scan -pairs BTC-USDT,ETH-USDT,SOL-USDT -interval 30s -count 10
```

Le premier contrôle est immédiat. Le délai après chaque contrôle vaut une minute par défaut,
avec un minimum de cinq secondes. `-count 0` (par défaut) continue jusqu’à Ctrl+C.
Les options `-size-usdt 500`, `-min-volume-usdt 50000000` et `-max-spread-bps 2` règlent les seuils.
`-demo` sélectionne les données de démonstration.

La sortie contient une ligne JSON horodatée par événement, avec les mesures et motifs dans `result`.

| `kind` | Signification |
|---|---|
| `initial` | Première décision exploitable pour la paire |
| `entered` ou `exited` | La paire satisfait désormais les critères ou cesse de les satisfaire |
| `unavailable` | Données absentes, invalides ou indisponibles. La décision précédente est conservée |
| `recovered` | Retour de données valides avec la même décision. Si elle a changé, seule la transition est émise |

Les observations inchangées restent silencieuses. Un échec réseau compte comme une tentative
et le scanner réessaie au prochain contrôle. Si la dernière requête d’une série bornée échoue,
la commande signale une erreur. L’état de surveillance reste en mémoire jusqu’à l’arrêt.

## Indicateurs techniques Spot

L’outil MCP `get_spot_indicators` renvoie les dernières valeurs calculées sur une série
de [bougies clôturées](#bougies-ohlcv-spot). Choisissez `1m`, `5m` (par défaut), `1h`, `4h`, `1d` (jour UTC) ou `1d_okx` (jour OKX clos à 16:00 UTC),
avec 50 à 600 bougies consécutives, 250 par défaut comme pour les [indicateurs conservés](#indicateurs-conservés).

```json
{"instrument":"BTC-USDT","timeframe":"5m","limit":250}
```

`window` indique la première ouverture, la dernière clôture UTC et son cours. Utilisez
`window.end` comme `as_of` et ajoutez `"offline":true` pour reproduire le calcul depuis
le cache. Une série incomplète déclenche une erreur avec la première lacune.

| Indicateur | Calcul |
|---|---|
| RSI 14 | Gains et pertes lissés selon Wilder sur les variations de clôture. Une série constante donne 50 |
| ATR 14 | Lissage de Wilder sur le plus grand écart entre le haut, le bas et la clôture précédente |
| EMA 20 et 50 | Moyenne simple initiale puis pondération exponentielle de coefficient 2 / (période + 1) |
| MACD | EMA 12 moins EMA 26, signal EMA 9 des différences disponibles, histogramme égal à MACD moins signal |
| Bandes de Bollinger | Moyenne des 20 dernières clôtures, plus ou moins deux écarts types de population |
| SMA 50 et 200 | Moyennes simples des clôtures, la seconde à partir de 200 bougies |
| Ratio de volume | Volume en USDT de la bougie sur la moyenne des 20 précédentes |

Les valeurs sont arrondies à 12 chiffres significatifs. La taille de la fenêtre détermine
l’initialisation des moyennes et peut donc modifier les valeurs lissées.

### Indicateurs conservés

Le [magasin de données](#magasin-de-données-local) garde les indicateurs de ses bougies clôturées de 5m, 1h, 4h, 1d et 1d_okx : ceux du tableau ci-dessus. Les bougies restent la seule source : les indicateurs en sont calculés et peuvent l’être à nouveau à tout moment.

- **Une valeur par bougie.** Chaque valeur utilise exactement 250 bougies clôturées consécutives : elle ne dépend de rien d’autre et ne change jamais. Une bougie qui ne les a pas, par exemple juste après une cotation ou un trou, n’a pas de valeur ; elle en reçoit une quand le trou est comblé.
- **Démon.** `daemon run` les calcule juste après les bougies : tout l’historique du magasin au premier passage, puis les nouvelles bougies. `-indicators=false` le désactive. Sur 134 796 bougies de 33 séries, le premier calcul a pris 2,7 s, et la partie bougies du magasin est passée de 12,6 à 31 Mo.
- **Lecture.** `get_indicator_history` et `okx-mcp indicators show` donnent une ligne par bougie et les croisements : MACD et son signal, EMA 20 et 50, clôture et SMA 200, RSI qui passe sous 30 ou au-dessus de 70, clôtures qui sortent des bandes de Bollinger. Les valeurs absentes du magasin sont calculées à la volée à partir de ses bougies, complétées au besoin depuis les données publiques d’OKX. `current` ajoute la bougie en cours au dernier prix : ces valeurs sont provisoires, jamais enregistrées, et sans ATR ni volume.
- **Un seul moteur.** `get_spot_indicators`, la veille et les détecteurs en plugin utilisent les mêmes formules. Le détecteur `rsi` de la veille garde les 99 heures clôturées et l’heure en cours de `watch.py` : par rapport à 250 heures, son RSI s’écarte de 0,17 point au plus sur les paires testées.
- **Rétention.** Les indicateurs quittent le magasin avec leurs bougies.

```sh
okx-mcp indicators show -instrument SOL-USDT -timeframe 1h -limit 24 -current
okx-mcp indicators update                # calcule ce qui manque pour toutes les séries du magasin
okx-mcp indicators rebuild -instrument SOL-USDT   # recalcule tout
okx-mcp indicators export -instrument SOL-USDT -timeframe 1h -since 2026-12-01 -out sol.csv
```

Ces indicateurs redisent surtout le prix, et plusieurs s’accordent par construction. Ils décrivent le passé : tester une règle sur l’historique avant de s’y fier.

## Supports et résistances Spot

`get_spot_levels` utilise les mêmes paramètres et contrôles que les [indicateurs](#indicateurs-techniques-spot).

```json
{"instrument":"BTC-USDT","timeframe":"5m","limit":120}
```

Un creux doit être au plus bas des deux bougies précédentes et strictement sous les deux
suivantes. La règle est inversée pour les sommets. Sur un plateau, seule la dernière bougie
peut compter. Les deux dernières bougies de la fenêtre ne peuvent donc pas constituer des
pivots confirmés.

Les creux et les sommets sont regroupés séparément, par prix croissant. Une zone exige au moins
deux tests distincts et sa largeur ne peut dépasser 0,2 % de sa borne basse. Les supports entièrement
au-dessus du dernier cours de clôture et les résistances entièrement en dessous sont écartés.
Le résultat présente jusqu’à dix zones de chaque côté, de la plus proche à la plus éloignée.

`first_test_at` et `last_test_at` datent les pivots en UTC. `confirmed_at` indique la clôture qui
a confirmé le dernier test. `distance_pct` mesure la distance absolue au bord le plus proche
en pourcentage du dernier cours, avec zéro à l’intérieur de la zone. Les listes peuvent être vides.
Ces zones décrivent les observations de la fenêtre et ne prédisent pas un rebond.

## Scanner de liquidité Spot

L’outil MCP `scan_spot_liquidity` vérifie une liste de paires Spot cotées en USDT pour un montant donné.
Il fonctionne **sans clé API**, y compris lorsque le trading est désactivé. Chaque appel lit les deux listes publiques
d’instruments et de cotations Spot. Il ne consulte aucun compte et ne passe aucun ordre.

Après avoir [compilé le serveur](#installation), connecter le client MCP au nouveau binaire avec l’argument
`serve`. Si un ancien serveur tourne déjà, le redémarrer avec le nouveau binaire. Dans le client MCP, on peut par exemple demander

> Vérifie la liquidité de BTC-USDT, ETH-USDT et SOL-USDT pour 500 USDT avec scan_spot_liquidity. Explique les rejets et précise l’heure de chaque relevé.

Le client peut envoyer les arguments suivants à l’outil.

```json
{
  "pairs": ["BTC-USDT", "ETH-USDT", "SOL-USDT"],
  "size_usdt": "500",
  "min_volume_24h_usdt": "50000000",
  "max_spread_bps": "2"
}
```

Seul `pairs` est obligatoire. Indiquer de 1 à 100 paires distinctes. La casse et les espaces en début et fin
de nom sont normalisés. Les trois paramètres numériques sont des chaînes décimales et l’exemple montre leurs
valeurs par défaut. La taille doit être positive. Le volume minimum et l’écart maximum acceptent zéro.

Le scanner vérifie que la paire est active et que les règles de prix et de quantité sont disponibles.
Il applique ensuite trois seuils inclusifs, avant tout arrondi d’affichage.

| Mesure | Condition par défaut | Motif de rejet |
|---|---|---|
| `volume_24h_usdt` | Au moins 50 millions d’USDT échangés sur 24 h | `low_volume` |
| `spread_bps` | Au plus 2 points de base entre les meilleurs prix, par rapport à leur moyenne | `wide_spread` |
| `level_usdt` | Au moins 5 fois la taille demandée de chaque côté au meilleur prix, soit 2 500 USDT pour 500 USDT | `insufficient_level` |

La réponse contient l’heure du scan (`generated_at`), les seuils appliqués et une ligne par paire dans
`results`, dans l’ordre demandé. Chaque ligne donne `instrument`, l’heure UTC du relevé si disponible
(`observed_at`), les mesures calculables, un statut (`status`) et les motifs (`reasons`).

- `passed` indique que les trois seuils sont satisfaits.
- `rejected` indique quels seuils ont échoué. Plusieurs motifs peuvent se cumuler.
- `unavailable` indique une paire inactive ou des données manquantes, dupliquées ou invalides.
  Un relevé de plus de 15 secondes (`stale_ticker`) ou en avance de plus de 2 secondes (`future_ticker`)
  est écarté, tout comme un meilleur achat supérieur ou égal à la meilleure vente (`crossed_book`).

Lorsque `evaluated` vaut zéro, aucune paire n’a pu être évaluée. Si `evaluated` est positif et `passed`
vaut zéro, toutes les paires évaluées ont échoué aux filtres. Une panne de la requête publique produit
une erreur de l’outil. Le scanner ne remplace jamais un relevé par les exemples du simulateur.

Ce contrôle ponctuel porte sur le premier niveau du carnet. Il ne mesure ni le glissement sur plusieurs
niveaux ni la stabilité de la liquidité. Un résultat favorable ne garantit aucune exécution.

## Rentabilité des cycles Spot

L’outil MCP `calculate_spot_profitability` calcule les résultats de deux cycles indépendants à partir
de prix fournis. Il fonctionne hors ligne, sans clé, sans consultation du compte et sans envoi d’ordre.
Pour reproduire l’exemple du [simulateur Go](#simulation-spot-hors-ligne), appelez l’outil avec ces arguments.

```json
{"buy_price":"99","sell_price":"100"}
```

Les valeurs sont des chaînes décimales avec un point, sans exposant, de 20 chiffres au maximum
de chaque côté du point. Le champ `defaults_used` énumère les paramètres pour lesquels le calcul
a repris les hypothèses du prototype. Un point de base (pb) vaut 0,01 %.

| Paramètres | Valeurs par défaut | Rôle |
|---|---|---|
| `buy_price`, `sell_price` | Obligatoires | Prix d’exécution en USDT par unité, strictement positifs, écart et glissement inclus |
| `size_usdt` | 500 | Montant initial en USDT ou valeur brute des unités vendues, strictement positif |
| `buy_fee_bps`, `sell_fee_bps` | 10 chacun | Commissions en pb, de 0 inclus à 10 000 exclus, prélevées sur l’actif reçu à chaque étape |
| `win_probability_pct` | 60 | Probabilité de succès supposée, entre 0 et 100 % inclus |
| `gain_bps`, `loss_bps` | 60 et 40 | Amplitudes brutes du gain et de la perte du modèle, toutes deux positives en pb |
| `other_costs_bps` | 4 | Coût supplémentaire de l’aller-retour en pb, positif ou nul, réservé au modèle probabiliste |

- **Achat puis vente** (`buy_then_sell`). Les 500 USDT achètent des unités à 99. Leur revente à 100
  donne environ **+4,040909 USDT** (`net_usdt`). Le prix de vente à l’équilibre
  (`break_even_sell_price`) est d’environ 99,198297 USDT.
- **Vente puis rachat** (`sell_then_buy`). La vente de 5 unités déjà détenues à 100 finance leur
  rachat à 99. Le solde augmente de **0,04040909 unité** environ (`net_base`). Le prix maximal
  de rachat pour conserver les 5 unités (`break_even_buy_price`) est de 99,8001 USDT.

Ces deux calculs supposent des exécutions complètes, sans arrondi au pas de prix ou de quantité.
Si vous utilisez les prix moyens de [l’analyse du carnet](#profondeur-et-glissement), vérifiez que
la quantité a pu être entièrement exécutée. Le glissement est déjà compris dans ces prix.

Le **modèle probabiliste** (`binary_model`) utilise des hypothèses indépendantes des deux prix.
Il pondère le gain et la perte selon la probabilité fournie, puis soustrait la somme des deux
commissions et des autres coûts. Avec les valeurs par défaut, l’espérance est de **−4 pb**, soit
**−0,20 USDT** sur 500 USDT. L’équilibre exige 64 % de succès (`break_even_probability_pct`).
Au-delà de 100 %, `break_even_possible` vaut `false`. L’outil ne prédit aucune probabilité de succès.
`illustrative` vaut `true` dès que la probabilité, le gain ou la perte reprend une valeur par défaut :
le résultat n’est alors qu’un exemple, pas une estimation pour ce marché.

## Portefeuille fictif Spot

L’outil MCP `simulate_spot_portfolio` rejoue les mouvements fictifs d’un portefeuille et compare
sa valeur finale à celle d’un témoin qui conserve les mêmes actifs de départ. Il fonctionne sans
réseau, sans clé et sans accès au compte. Chaque appel repart des soldes fournis.
Pour prolonger une simulation, renvoyez les soldes initiaux et la liste complète des mouvements.

### Exemple de vente puis rachat

Le scénario démarre avec 80 SOL dont 60 protégés, et 2 000 USDT disponibles. Les prix et
les quantités sont fictifs. Les montants reçus incluent déjà les frais.

```json
{
  "initial": [
    {"asset":"SOL","protected":"60","available":"20","price_usdt":"100"},
    {"asset":"USDT","available":"2000"}
  ],
  "events": [
    {"kind":"sell","cycle_id":"s1","asset":"SOL","amount":"5","received":"499.5"},
    {"kind":"deposit","asset":"USDT","amount":"100"},
    {"kind":"close","cycle_id":"s1","asset":"SOL","amount":"499.5","received":"5.04"}
  ]
}
```

Après la vente, les 499,5 USDT restent réservés au rachat de SOL pour le cycle `s1`.
Pour examiner la réserve dans `open_cycles`, retirez le dernier événement de l’exemple.
L’apport de 100 USDT bénéficie aux deux portefeuilles. Le rachat restitue 5 SOL au capital
disponible et isole 0,04 SOL de gain. À 100 USDT par SOL, le portefeuille géré vaut
**10 104 USDT** et le témoin **10 100 USDT**. L’écart est de **+4 USDT**.

### Décrire les mouvements

`initial` contient de 1 à 100 actifs distincts. Déclarez chaque actif utilisé, même avec un solde nul.
Les champs `protected` et `available` valent zéro par défaut. Le prix final `price_usdt` est obligatoire
et strictement positif, sauf pour USDT qui vaut toujours 1 et dont la ligne peut être omise.
Les quantités et prix sont des chaînes décimales sans exposant, avec au plus 20 chiffres de chaque
côté du point. Les montants des mouvements doivent être strictement positifs.

`events` est facultatif. Les mouvements sont appliqués dans l’ordre de la liste, jusqu’à 1 000 par appel.

| `kind` | `asset` | `amount` | `received` |
|---|---|---|---|
| `deposit` ou `withdraw` | Devise du flux | Quantité ajoutée ou retirée des deux portefeuilles | Omettre |
| `buy` | Crypto achetée | USDT disponibles dépensés | Unités nettes réservées à la revente |
| `sell` | Crypto vendue | Unités disponibles vendues | USDT nets réservés au rachat |
| `close` | Même crypto qu’à l’ouverture | Réserve entière du cycle | USDT nets après revente ou unités nettes après rachat |

Attribuez à chaque ouverture un `cycle_id` unique de 1 à 64 caractères (lettres ASCII, chiffres,
point, tiret ou tiret bas). Réutilisez-le uniquement pour sa clôture. Les apports et retraits
n’ont aucun `cycle_id`. Un solde disponible insuffisant, une réserve différente ou déjà consommée
invalide le scénario entier. L’erreur indique l’élément en cause, avec des indices à partir de zéro.

### Lire les soldes

Dans `balances`, le total de chaque actif additionne le socle protégé (`protected`), le disponible
(`available`), les réserves (`reserved`) et les gains isolés (`gains`). Seul le disponible peut
financer une nouvelle opération ou un retrait. Une perte réduit ce disponible sans compensation.
`closed_cycles` détaille le résultat signé par cycle dans la devise engagée au départ.

`passive` suit le solde initial augmenté des flux externes nets (`net_flow`). Les deux valorisations
utilisent les mêmes prix finaux. `difference_usdt` vaut `managed_usdt` moins `passive_usdt` et tient
compte des réserves ouvertes, déjà incluses une fois dans le total. Cet écart peut donc varier avant
la clôture des cycles.

L’outil prend les montants nets comme hypothèses. Il ne vérifie pas la faisabilité d’une exécution
sur le marché. Pour calculer les exécutions à partir de prix et de quantités disponibles,
utilisez le [courtier fictif](#courtier-fictif-et-journal-local).

## Courtier fictif et journal local

Le courtier traite des ordres limités Spot contre USDT sur des données fournies par l’utilisateur.
Il ne se connecte ni à OKX ni à un compte de démonstration. Deux interfaces utilisent le même moteur.

- **MCP** — `simulate_spot_orders` rejoue en mémoire le scénario complet à chaque appel, sans lire ni écrire de journal.
- **Terminal** — `okx-mcp paper` enregistre les événements dans le répertoire indiqué par `-journal`. Sans `-input`, la commande reconstruit le rapport depuis les fichiers existants.

### Reprendre un cycle après redémarrage

Depuis la racine du dépôt, compilez le binaire puis lancez les deux lots fictifs avec un répertoire dédié.

```bash
go build -trimpath -o okx-mcp ./cmd/okx-mcp
./okx-mcp paper -journal state/exemple-sol -input examples/paper/entry.json
./okx-mcp paper -journal state/exemple-sol -input examples/paper/exit.json
./okx-mcp paper -journal state/exemple-sol
```

1. Le [premier lot](examples/paper/entry.json) réserve 5 SOL. La première offre arrive à 25 ms, avant la fin de la latence de 50 ms. À 50 ms, seuls 2 SOL trouvent preneur à 100 USDT. Après commission, 199,8 USDT sont réservés au rachat.
2. Le [deuxième lot](examples/paper/exit.json) fait expirer le reliquat de 3 SOL à 3 000 ms. Le rachat utilise uniquement la réserve et s’exécute en deux fois. Il restitue 2,00799 SOL nets et laisse 0,81 USDT.
3. La dernière commande relit le journal. Au prix fictif de 100 USDT par SOL, le résultat attendu est de **10 001,609 USDT** contre **10 000 USDT** pour le témoin. Répéter les commandes avec les mêmes identifiants conserve ce résultat.

Pour reproduire le premier état via MCP, passez le contenu de `entry.json` comme arguments.
Pour obtenir l’état final, ajoutez les événements de `exit.json` à la fin de son tableau `events`.

### Entrées du courtier

Le premier lot définit les soldes `initial` du [portefeuille fictif](#portefeuille-fictif-spot) et
les règles `markets` de chaque actif de base. Un lot suivant peut contenir uniquement `events`.
La configuration initiale reste fixe. Les quantités, prix et taux sont des chaînes décimales.
Les temps sont des entiers en millisecondes.

| Règle dans `markets` | Application à chaque ouverture et sortie |
|---|---|
| `asset` | Actif de base déclaré dans `initial`, par exemple `SOL` pour SOL-USDT |
| `tick_size` | Arrondir le prix limite à la baisse pour un achat et à la hausse pour une vente |
| `lot_size` | Arrondir la quantité de base à la baisse |
| `min_size`, `max_size` | Refuser les ordres hors limites après arrondi. Le maximum est facultatif |

Chaque événement possède un `id` unique, un `at_ms` positif ou nul et un `kind`.
L’horloge avance uniquement avec les événements, dans l’ordre fourni. Deux événements peuvent
avoir la même heure. Leurs identifiants suivent les mêmes règles que les `cycle_id` du portefeuille.

| `kind` | Autres champs et comportement |
|---|---|
| `buy`, `sell` | `asset`, `price`, `quantity` en unités de base et `ttl_ms`. L’identifiant de l’ouverture devient celui du cycle. Les fonds nécessaires sont réservés dès la soumission. |
| `ask`, `bid` | `asset`, `price` aligné sur le pas, `quantity`. Une offre de vente sert les achats et une offre d’achat sert les ventes. |
| `close` | `order_id` de l’ouverture, `price` et `ttl_ms`. Le sens et la taille sont déduits de la réserve. L’ouverture doit être terminée, expirée ou annulée avec au moins une exécution. |
| `cancel` | `order_id` de l’ordre actif à annuler. Les exécutions déjà effectuées restent acquises. |
| `tick` | Avance l’heure et traite les expirations, sans apport de liquidité. |
| `deposit`, `withdraw` | `asset` et `quantity`. Même mouvement sur le portefeuille et le témoin. |

Une entrée ou une sortie est exécutable à partir de `at_ms + latency_ms` inclus et expire
à `at_ms + ttl_ms` exclu. La latence vaut zéro par défaut et doit rester inférieure à la durée
de validité, limitée à 86 400 000 ms. Tant qu’une sortie partielle reste active, elle seule
peut utiliser la réserve. Après expiration ou annulation, un nouveau `close` avec un nouvel `id`
et le même `order_id` reprend le solde. Une réserve sous le minimum reste visible et bloquée.

**Hypothèse de liquidité.** Chaque `bid` ou `ask` représente une quantité nouvelle et exécutable
à ce prix. Les ordres compatibles la partagent une seule fois, par priorité de prix, puis d’heure
d’activation et enfin d’arrivée. La quantité inutilisée disparaît. Ne recopiez pas des instantanés
successifs d’un même carnet sans isoler la liquidité nouvelle. Le moteur ne modélise pas la file
d’attente réelle ni la probabilité d’exécution.

### Frais, soldes et journal

Chaque ordre peut fixer `fee_bps` entre 0 inclus et 10 000 exclus, avec zéro par défaut.
À chaque exécution, le courtier arrondit la commission au supérieur à 18 décimales et la déduit de
l’actif reçu. Pour la payer avec un troisième jeton, indiquez son symbole dans `fee_asset` et déclarez
son solde disponible et son prix initial en USDT dans `initial`. Un solde insuffisant fait échouer le lot.

Le rapport présente les ordres dans `orders`, les exécutions et commissions dans `fills` et le bilan
dans `portfolio`. Pendant une sortie partielle, `recovered` reste réservé. Après la sortie, un reliquat
d’arrondi ou de prix favorable apparaît dans `residual`. Il compte dans le total et reste isolé.
Le résultat du cycle est exprimé dans la devise engagée. Pour inclure aussi les reliquats et les frais
payés dans un troisième jeton, consultez `portfolio.difference_usdt`.

La commande accepte un fichier ou `-input -` pour lire un objet JSON sur l’entrée standard.
Un lot contient jusqu’à 1 000 événements. Le journal utilise des fichiers JSON numérotés de 8 Mio
au maximum dans un dossier dédié sur un système de fichiers local acceptant les liens physiques.
Chaque lot valide est publié en une fois. Les événements identiques déjà enregistrés sont ignorés.
Un identifiant réutilisé avec un contenu différent, un retour en arrière de l’horloge ou un fichier
illisible interrompt le traitement. En cas de conflit entre deux écritures, rejouez le même lot
avec les mêmes identifiants. Conservez les fichiers numérotés ensemble et dans leur ordre d’origine.

## Contrôles de risque du courtier fictif

Ajoutez **`"risk": {}`** au premier lot de `paper` ou au scénario de `simulate_spot_orders` pour
activer les contrôles. Sans ce champ, les anciens scénarios conservent leur comportement et
aucune des limites ci-dessous ne s’applique. Les paramètres du journal restent fixes après
l’initialisation. Utilisez un nouveau dossier pour changer de configuration. Ces contrôles
concernent uniquement le courtier fictif. Ils n’interviennent jamais dans les ordres réels.

### Reproduire un arrêt d’urgence

Depuis la racine du dépôt, exécutez le [scénario de contrôle](examples/paper/risk.json).

```bash
./okx-mcp paper -journal state/exemple-risque -input examples/paper/risk.json
./okx-mcp paper -journal state/exemple-risque
```

Avec 10 000 USDT de valeur initiale, la vente de 6 SOL à 100 dépasse le plafond de 500 USDT.
Le courtier la refuse et accepte ensuite une vente de 4 SOL. Après exécution de 2 SOL, `halt`
annule le reliquat et bloque une nouvelle entrée. Le rachat des 2 SOL vendus reste possible.
Le scénario vérifie ensuite les deux soldes et consigne la reprise. Le portefeuille retrouve
80 SOL et 2 000 USDT dans cet exemple sans frais.

`risk.log` conserve les motifs des refus, annulations, suspensions et reprises par identifiant
d’événement. Un refus de risque laisse le rejeu continuer. Une erreur de format ou de comptabilité
invalide toujours le lot. Vérifiez aussi `risk.blocks` pour les suspensions globales,
`risk.assets` pour les pauses par actif et `risk.active_cycles` pour les engagements en cours.

### Paramètres expérimentaux

Ces nombres entiers proviennent des hypothèses du [cahier des charges](new-features-gpt/strategie_scalping_ia_okx.md).
Les champs omis ou à zéro dans `risk` reprennent la valeur par défaut. Un point de base (pb) vaut 0,01 %.

| Champ | Défaut | Effet |
|---|---:|---|
| `max_size_bps` | 500 | Limite chaque cycle à 5 % de la valeur courante du portefeuille |
| `budget_bps` | 5 | Plafonne la perte estimée par cycle à 0,05 % du portefeuille |
| `stress_bps` | 70 | Modélise le mouvement défavorable et les coûts de sortie en proportion du montant engagé |
| `max_cycles` | 2 | Compte les ordres d’entrée en attente et les cycles ouverts jusqu’à leur règlement |
| `daily_loss_bps` | 50 | Suspend les entrées dès une perte tactique de 0,5 % de la valeur de début de journée UTC |
| `drawdown_bps` | 500 | Suspend les entrées dès une baisse de 5 % depuis le sommet corrigé des flux |
| `loss_streak` | 3 | Déclenche une pause après trois cycles déficitaires consécutifs sur le même actif |
| `pause_ms` | 1 800 000 | Maintient la pause pendant 30 minutes de temps simulé |

Indiquez le même `group` dans les lignes de `markets` des actifs corrélés. Chaque groupe accepte
un seul cycle à la fois. Par défaut, chaque actif constitue son propre groupe. Une entrée
partiellement exécutée puis expirée conserve sa place jusqu’au règlement du cycle.

Après arrondi, le courtier multiplie la quantité par le plus élevé du prix limite et du dernier
prix de valorisation. À l’exécution, il tient également compte du prix proposé. Il refuse les
montants supérieurs au plafond ou dont la perte sous stress dépasse le budget. Par exemple,
500 USDT à 70 pb représentent 3,50 USDT de perte estimée pour un budget de 5 USDT.
Une simulation peut dépasser cette estimation. Les limites sont réévaluées sur les entrées
encore actives. Les sorties restent soumises aux réserves, aux règles de marché et à la liquidité.

### Suivre les pertes et reprendre

Les événements de contrôle ont aussi un `id` et un `at_ms`. L’horloge et les prix sont fournis
par le scénario. Le courtier ne surveille aucun flux externe.

| `kind` | Champs et comportement |
|---|---|
| `mark` | Actualise `price` en USDT pour `asset` dans les deux portefeuilles. Les événements `bid` et `ask` servent aux exécutions et ne changent pas cette valorisation. |
| `halt`, `feed_lost`, `unknown_order` | Suspend les entrées et annule leurs reliquats, sans liquider les avoirs ni annuler les sorties. Une `note` peut préciser la cause. |
| `reconcile` | Compare `quantity` au total de `asset`, réserves et reliquats inclus. Un écart suspend les entrées sans modifier les soldes. Chaque actif en écart doit ensuite être vérifié avec succès. |
| `resume` | Demande la levée des suspensions avec une `note` obligatoire. Un écart non résolu, la limite quotidienne ou une baisse toujours au seuil empêchent la reprise. La pause par actif suit sa propre échéance. |

Le résultat tactique quotidien (`daily_tactical_usdt`) mesure la variation de l’écart entre
le portefeuille géré et le témoin, cycles ouverts inclus. La dernière valorisation connue avant
le premier événement du jour sert de référence. Les journées suivent les bornes UTC de `at_ms`.
La suspension quotidienne reste active jusqu’au jour suivant.

Le calcul de `drawdown_bps` inclut le socle protégé. Lors d’un apport ou retrait, le sommet
de référence est multiplié par le rapport des valeurs après et avant le flux, pour conserver
le pourcentage de baisse. Après un franchissement, il faut repasser sous le seuil et consigner
une reprise. Les séries de pertes tiennent compte des reliquats et des commissions en jeton tiers.

## Rejeu des stratégies Spot

La commande `backtest` simule des décisions horodatées, sans clé ni accès réseau.
Elle active systématiquement les [contrôles de risque](#contrôles-de-risque-du-courtier-fictif).
Lancez l’[exemple haussier](examples/backtest/up.json) depuis la racine du dépôt.

```bash
go build -trimpath -o okx-mcp ./cmd/okx-mcp
./okx-mcp backtest -input examples/backtest/up.json
```

Le scénario définit `initial`, `markets`, éventuellement `risk`, puis des `plans` et des `events`.
Chaque plan donne un identifiant unique, une heure en millisecondes, un actif, un régime déjà connu,
une quantité de base et un prix limite. Les identifiants de plan sont limités à 48 caractères.
Le préfixe `__` est réservé au moteur. Les événements du courtier décrivent les observations du
marché et les flux. Seule la stratégie crée les ordres. À heure égale, les observations précèdent les plans.

Avec `uptrend`, le moteur achète puis demande la revente des unités nettes à la première
valorisation `mark` qui atteint l’objectif ou l’invalidation, ou à l’échéance au dernier prix connu.
Les seuils partent de la limite arrondie. Les paramètres par défaut sont `target_bps` de 60,
`stop_bps` de 40, `hold_ms` de 300 000 depuis le plan et `ttl_ms` de 3 000 par ordre.
Les frais `fee_bps` et la latence `latency_ms` valent zéro si omis. Précisez-les pour chaque plan.
Une sortie annule le reliquat d’entrée et attend ensuite de la liquidité après latence.
Le rejeu s’arrête à la dernière heure fournie. Ajoutez un `tick` pour faire avancer l’horloge.

`attempts` indique les abstentions, déclencheurs, cycles ouverts et résultats réalisés.
`broker` détaille ordres, exécutions, risque et soldes. L’exemple réalise +1,596202 USDT après frais.

### Vente puis rachat

Pour `downtrend`, déclarez explicitement les actifs autorisés dans `sell_assets`.
Dans [l’exemple baissier](examples/backtest/down.json), le courtier vend 2 SOL déjà disponibles.
Il réserve les 199,8 USDT nets au seul rachat de SOL. Une baisse déclenche l’objectif et une
hausse déclenche l’invalidation. Le rachat à 99 laisse un gain de 0,015982 SOL et 0,018 USDT
de reliquat. Aucun apport ne compense une perte. Une sortie suspendue à la suite d’un
`feed_lost` ou d’un `unknown_order` laisse la réserve ouverte pour examen.

```bash
./okx-mcp backtest -input examples/backtest/down.json
```

### Évaluer les coûts et les non-exécutions

`backtest_spot` accepte les mêmes arguments JSON que la commande `backtest`. L’[exemple de stress](examples/backtest/stress.json)
montre une entrée exécutée à hauteur de 1,5 SOL sur 2. La simulation de référence dégage
0,8975518 USDT. Avec 50 ms de délai supplémentaire, l’offre arrive trop tôt et rien ne s’exécute.

Le tableau `events` accepte les observations et flux du courtier, dans l’ordre, avec des identifiants
uniques. Les niveaux `bid` et `ask` apportent chacun de la liquidité nouvelle à leur prix.
`exit_tolerance_bps` élargit la limite de sortie au-delà du prix de déclenchement, de zéro par défaut.
Un événement `mark` ne fournit jamais de liquidité. Pour tester les déclencheurs sur bougies,
fournissez dans `minutes` du plan 21 à 600 bougies consécutives avec `end_ms`, `high`, `low`,
`close` et `volume`, jusqu’à la dernière minute clôturée. La hausse requiert un repli vers
l’EMA 20 puis une clôture au-dessus du haut précédent avec un volume supérieur à la médiane
des 20 bougies antérieures. La baisse requiert un rebond vers l’EMA puis une clôture sous
le bas précédent. En l’absence de bougies, le plan représente un signal fourni par l’appelant.

`summary` compte les refus, non-exécutions et cycles ouverts ou clos. Le glissement signé
compare chaque exécution au dernier prix de valorisation connu à la soumission. Un coût positif
est défavorable. Les frais et le glissement figurent déjà dans le bilan. Les résultats des cycles
clos incluent les reliquats valorisés à la clôture. Le bloc facultatif `stress` lance un second
rejeu indépendant avec `extra_latency_ms`, `extra_fee_bps`, `adverse_bps` et `remove_liquidity_bps`.
Après réduction de la liquidité, le moteur arrondit la quantité disponible au pas `lot_size`
du marché, vers le bas. Les statistiques correspondantes figurent dans `stressed`.

### Comparaison quotidienne avec le HODL

Le tableau `daily` fournit un point par jour UTC observé, avec les soldes par actif, les valeurs
gérée et passive, les flux du jour valorisés à l’heure du mouvement, l’écart, les coûts, les refus
et la plus forte baisse du jour depuis le sommet corrigé des flux. Les deux portefeuilles
commencent à l’identique. Le témoin conserve ses unités et reçoit les mêmes apports et retraits.
Toutes les valeurs monétaires restent en USDT.

Dans [l’exemple sur deux jours](examples/backtest/benchmark.json), le bloc facultatif `dca` ajoute
un troisième portefeuille. Il investit `amount_usdt` à partir de `start_ms`, toutes les
`interval_ms` millisecondes, au maximum `count` fois. Les achats théoriques utilisent le dernier
prix connu, le pas de quantité et `fee_bps`, sans modéliser la profondeur. Le budget complet doit
tenir dans la trésorerie libre initiale. Un retrait impossible à reproduire interrompt la comparaison.
Les soldes finaux de cet exemple sont 8 396,596202 USDT en gestion simulée, 8 395 en conservation
passive et 8 374,82 avec achats programmés.

### Évaluation prédictive hors échantillon

Le bloc `model` fixe deux dates en millisecondes, `calibration_ms` puis `test_ms`.
L’entraînement précède la première, la calibration occupe la période intermédiaire et le test
commence à la seconde. Les plans dont l’horizon maximal déborde sur la période suivante sont
écartés. Le générateur Go ci-dessous crée 128 journées **synthétiques** pour tester cette séparation.

```bash
go run ./examples/backtest model | ./okx-mcp backtest -input -
```

Deux régressions logistiques régularisées utilisent la direction, le rapport limite/prix, le montant,
les frais, la part de latence dans la validité, les seuils et l’horizon connus au départ.
Le moteur ajuste la normalisation sur l’entraînement et calibre chaque score par une seconde
régression sur la période intermédiaire. Chaque ajustement exige au moins quatre observations
étiquetées et les deux issues. Une entrée même partielle compte comme exécutée. La réussite
correspond à un résultat positif en USDT pour les cycles clos. Les issues inconnues sont exclues
du calcul concerné. Les abstentions initiales restent hors de l’échantillon.

Sur le test, `execution` et `success_if_closed` comparent le score de Brier à celui de la fréquence
historique par régime avec lissage de Laplace. Un score plus bas indique une erreur moindre.
Les classes de probabilité non vides donnent leur fréquence observée et un intervalle de Wilson
à 95 %. Les séries peuvent être corrélées, ces intervalles sont indicatifs.

Un rejeu indépendant conserve les occasions admissibles dont les deux probabilités atteignent
50 %. `reference_test_excess_usdt` et `filtered_test_excess_usdt` mesurent la variation de l’écart
au témoin pendant le test. `results_by_regime` détaille les cycles clos initiés sur cette période.
Dans [l’exemple synthétique](examples/backtest/main.go), le filtre fait moins bien que les règles
simples. Le modèle ne pilote aucun ordre et ne modifie pas le portefeuille de référence.

### Tableau de bord et alertes de simulation

L’option `-dashboard` de la commande locale produit un fichier HTML autonome. Le rapport JSON
reste disponible sur la sortie standard. Depuis la racine du dépôt, générez un [exemple de 14 jours fictifs](examples/backtest/main.go) avec trois incidents.

```bash
mkdir -p build
go run ./examples/backtest dashboard | ./okx-mcp backtest -input - -dashboard build/simulation-demo.html
```

Ouvrez `build/simulation-demo.html` dans un navigateur avec JavaScript activé.
Choisissez **Valeur** ou **Écart au HODL**. Survolez la courbe ou utilisez les flèches du clavier
pour consulter un jour UTC. Le journal filtre les cycles par état et affiche leurs frais,
leur glissement et leur résultat dans la devise du cycle. Les comparaisons de stress et du
modèle apparaissent si le scénario les demande.

Dans le JSON de la commande et de `backtest_spot`, `alerts` reprend les incidents du scénario
avec leur heure, leur identifiant et leur motif. Le niveau `critical` signale une suspension,
par exemple une coupure de flux ou un écart de solde. Le niveau `warning` indique notamment
un refus de taille. Les incidents résolus restent dans le rapport. Consultez `broker.risk.blocks`
pour les blocages encore actifs.

Le fichier contient les données du rapport, y compris les notes. Utilisez un nouveau nom à
chaque export, la commande refuse tout écrasement. Le tableau de bord fonctionne sans serveur,
sans surveillance en direct et sans notification externe. L’outil MCP ne crée aucun fichier.

### Échelle de paliers (stratégie T)

`okx-mcp backtest ladder` et l’outil `backtest_ladder` testent la stratégie T d’okx-trading sur une paire Spot USDT. Une part des jetons, le cœur, n’est jamais échangée. Le reste est réparti en paliers égaux sur une grille qui suit le prix. Un palier en jetons vend un pas au-dessus de la référence, puis place son rachat un pas sous la vente. Quand rien n’est vendu et que le prix baisse d’un pas, la référence le suit.

```bash
okx-mcp backtest ladder -instrument OP-USDT -steps 1.5,2,3
okx-mcp backtest ladder -instrument OP-USDT -start-from usdt -buyback same_quantity -stop-pct 8 -json
```

- **Départ.** `-start-from coins` (par défaut) vend d’abord. `usdt` achète d’abord, un pas d’écart sous le prix de départ. `mixed` démarre `-coin-pct` des paliers en jetons.
- **Rachat.** `all` (par défaut) dépense tous les USDT du palier : les jetons augmentent après une baisse. `same_quantity` rachète la quantité vendue et garde le gain en USDT.
- **Stop de hausse.** `-stop-pct N` rachète au marché un palier vendu dès que le prix dépasse sa vente de N %.
- **Valeurs par défaut.** Cœur de 50 %, 4 paliers, 100 USDT, frais maker 8 pb et taker 10 pb, 180 jours de bougies de 5 minutes.
- **Rapport.** Chaque pas est testé sur toute la fenêtre puis sur chaque moitié séparément. Le rapport compare le résultat à la conservation du jeton et donne les allers-retours par jour, le gain moyen par aller-retour et la variation du nombre de jetons.

Les bougies viennent du magasin local. Celles qui manquent sont demandées aux données publiques d’OKX, sans clé, puis enregistrées : le premier test d’une paire sur 180 jours prend environ une minute et demie. L’outil MCP demande au plus environ 18 000 bougies par appel. Pour un historique plus long, rappelez-le ou lancez `okx-mcp data backfill`. `-offline` ne lit que le magasin.

Les exécutions sont simplifiées. Dans une bougie, le prix suit ouverture, plus bas, plus haut, clôture quand elle clôture en hausse, sinon ouverture, plus haut, plus bas, clôture. Un ordre posé s’exécute à son propre prix, avec les frais maker. Le pas de prix, le lot, la taille minimale et la profondeur du carnet sont ignorés. Un palier ne vend jamais plus de jetons qu’il n’en a. Sur les bougies de l’étude d’okx-trading du 18 décembre 2026 (8 paires, 288 tests), le moteur redonne exactement les résultats de son script `tier_grid.py`.

## Simulation Spot hors ligne

Le [simulateur Go](examples/scalping/main.go) aide à répondre à deux questions.
La quantité affichée au meilleur prix suffit-elle pour la taille envisagée selon les filtres choisis ?
Dans un scénario fictif, quel mouvement couvre les frais d’un aller-retour ?

Le simulateur Go fonctionne indépendamment du serveur MCP. Il accepte jusqu’à 100 paires distinctes et des décimaux avec au plus 20 chiffres de chaque côté du séparateur.
Il ne demande aucune clé, ne lit aucun solde et ne transmet aucun ordre. Les options du serveur
`-demo` et `-enable-trading` ne s’appliquent pas au simulateur.

### Reproduire les exemples

Depuis la racine du dépôt, ces commandes fonctionnent sans réseau.

```bash
go run ./examples/scalping
go run ./examples/scalping --taille 100
go run ./examples/scalping --taille 2000
go run ./examples/scalping --achat 101 --vente 100
go run ./examples/scalping --proba 70
go run ./examples/scalping --help
```

### Lire les trois résultats

**1. Liquidité observée.** Avec les paramètres par défaut, le volume sur 24 h doit atteindre 50 millions
d’USDT, l’écart entre vente et achat doit rester inférieur ou égal à 2 points de base (pb)
et chaque côté du premier niveau doit couvrir au moins cinq fois la taille demandée.
Un point de base vaut 0,01 %. Le simulateur retient le plus petit de `bidPx × bidSz` et `askPx × askSz`.

| Relevé embarqué | Plus petit côté au meilleur prix | 100 USDT | 500 USDT | 2 000 USDT |
|---|---:|---|---|---|
| BTC-USDT | 5 952,05 USDT | À étudier | À étudier | Rejet |
| ETH-USDT | 914,47 USDT | À étudier | Rejet | Rejet |
| SOL-USDT | 6 003,23 USDT | À étudier | À étudier | Rejet |

À 500 USDT, le minimum exigé est de 2 500 USDT de chaque côté. Cela explique le rejet d’ETH.
Les trois relevés historiques ont des heures différentes. Ils ne permettent ni de classer les paires au même instant,
ni de garantir une exécution. « À étudier » indique seulement que les trois filtres sont satisfaits.

**2. Comptabilité de deux cycles indépendants.** Les prix fictifs sont fournis par `--achat` et `--vente`.
Ils restent indépendants des paires du tableau. Avec 500 USDT, un achat à 99, une vente à 100 et 10 pb
de frais par opération, le premier cycle rapporte 4,040909 USDT. Dans l’autre sens, vendre 5 unités
déjà détenues à 100 puis racheter à 99 ajoute 0,04040909 unité. Le seuil de rachat à l’équilibre
est de 99,8001 USDT. Les calculs supposent une exécution complète sans arrondi au pas de marché.

**3. Espérance théorique.** Le dernier calcul pondère un gain de 60 pb et une perte de 40 pb
avec une probabilité de succès fournie par l’utilisateur, puis retire 24 pb de coûts.
À 60 % de succès, le résultat moyen théorique est de **−0,20 USDT** sur 500 USDT. Le seuil
d’équilibre est de 64 %. Le scénario précédent décrit un cycle favorable précis, tandis que
cette moyenne inclut les échecs. Le simulateur n’estime pas la probabilité à partir du marché.

Pour vérifier la sensibilité des calculs, `--achat 101 --vente 100` donne une perte de 5,940099 USDT
sur le premier cycle. Dans un essai séparé, `--proba 70` porte l’espérance à +0,30 USDT sur 500 USDT
sans changer le filtre de liquidité.

### Changer les données et les hypothèses

| Option | Effet |
|---|---|
| Sans source explicite | Utilise les trois relevés embarqués ci-dessus. |
| `--json chemin/tickers.json` | Lit une réponse OKX enregistrée sous la forme `{"code":"0","data":[...]}`. Les dates sont historiques. |
| `--actualiser` | Effectue une requête publique ponctuelle à OKX. Ignore les relevés de plus de 15 s ou en avance de plus de 2 s. |
| `--paires BTC-USDT,ETH-USDT` | Sélectionne les paires Spot cotées en USDT. Avec un fichier ou le réseau, la sélection par défaut couvre BTC, ETH, SOL, XRP, LINK et DOT. |
| `--taille`, `--volume-min`, `--spread-max` | Règle le montant en USDT, le volume minimal en USDT sur 24 h et l’écart maximal en pb. |
| `--frais`, `--frais-achat`, `--frais-vente` | Fixe les frais en pb par opération. Les valeurs propres à chaque côté priment sur le taux commun. |
| `--gain`, `--perte`, `--autres-couts`, `--proba` | Règle les trois hypothèses en pb et la probabilité de succès en pourcentage pour le calcul d’espérance. |

Les options `--json` et `--actualiser` sont exclusives. Une ligne de données doit contenir
`instType` (`SPOT`), `instId`, `ts` (millisecondes UTC), `volCcy24h`, `bidPx`, `askPx`, `bidSz` et `askSz`.
Si aucun relevé n’est exploitable, le simulateur signale une erreur sans substituer les exemples embarqués.

Le [portefeuille fictif MCP](#portefeuille-fictif-spot) permet de comparer ces scénarios à la conservation passive.
Le [cahier des charges](new-features-gpt/strategie_scalping_ia_okx.md) décrit aussi le rejeu des ordres et un modèle à évaluer.
Le [suivi du développement](SUIVI_DEV.md) indique les étapes et les tests prévus.

<a id="development"></a>
## Compiler la distribution

La version par défaut est définie dans [VERSION](cmd/okx-mcp/VERSION). Les deux scripts acceptent également une version explicite. Utiliser la même valeur pour les binaires et les extensions. La compilation nécessite Bash, Go et `sha256sum`. La création des extensions utilise également Node.js et `npx`.

```sh
scripts/build.sh 1.4.1-beta
scripts/package-mcpb.sh 1.4.1-beta
(cd dist && sha256sum -c SHA256SUMS)
```

Le premier script construit six binaires avec CGO désactivé. Il déplace la distribution précédente sous `build/previous-*/dist`. Le second valide les manifestes, construit les quatre extensions `dist/okx-mcp-1.0.1-beta-<système>-<architecture>.mcpb` et actualise `dist/SHA256SUMS` pour les dix fichiers. Les deux scripts travaillent localement sans publier la distribution.

### Vérifier les modifications

```sh
go test -race -count=1 ./...
go vet ./...
go mod verify
```

Les tests Go couvrent l’aide, la version du plugin, les signatures REST, les permissions, les ordres sur doublures locales, les simulations, les rapports et les échanges MCP en mémoire.

### Rejouer les références JSON des 13 modules

Les [160 cas de référence](internal/mcpserver/testdata/skills/) couvrent les exemples de `list_skills`, les résultats et les rejets du [journal des audits](docs/AUDITS_PYTHON.md). Chaque cas associe un identifiant `id` et une entrée `data` à un objet `result` ou à `rejected: true`. Pour les rejets, le contrat porte sur l’échec sans résultat.

Depuis la racine, rejouer tous les cas ou cibler un seul module. Les tests compilent les plugins dans des dossiers temporaires.

```sh
go test -count=1 -v ./internal/mcpserver -run '^TestSkillReference'
go test -count=1 -v ./internal/mcpserver -run '^TestSkillReferenceGo$/^crypto-regime-analyzer$'
```

Les tests ne réécrivent jamais les fichiers de référence. Examiner chaque écart signalé par [le comparateur](internal/mcpserver/skills_reference_test.go) avant de modifier une référence.

| Champs | Règle de comparaison |
|---|---|
| `generated_at` de G02, G04 et G07, `diagnosed_at_utc` de G12 | L’heure du calcul varie à chaque exécution. Vérifier un horodatage RFC 3339 en UTC. La référence utilise le repère fixe `2026-12-01T00:00:00Z`. Les dates d’analyse et d’événements restent exactes. |
| `profit_factor` de G10 | Ce quotient est fourni sans arrondi. Accepter un écart maximal de `1e-12 × max(1, abs(référence))` pour les différences de calcul en virgule flottante. |
| G11, estimations des coefficients, erreurs types, statistiques t, constante, expositions, R², R² ajusté, rapport des pivots, séries calculées, volatilité résiduelle, autocorrélation, Durbin-Watson et VIF | Appliquer la même tolérance aux [champs numériques énumérés dans le comparateur](internal/mcpserver/skills_reference_test.go). L’ordre des sommes et des opérations matricielles peut modifier les dernières décimales. |
| Autres champs | Égalité exacte des valeurs JSON, y compris les décisions, seuils, tailles arrondies, compteurs et valeurs nulles. Vérifier les clés des objets et l’ordre des tableaux. |

### Repères dans le dépôt

| Dossier | Contenu |
|---|---|
| [cmd/okx-mcp](cmd/okx-mcp/) | Commandes, aide et version |
| [internal/mcpserver](internal/mcpserver/) | Outils, contrôles d’entrée, accès mobile et catalogue des modules |
| [internal/okx](internal/okx/) et [internal/credentials](internal/credentials/) | Client REST, signatures, permissions et trousseau |
| [internal/orderbook](internal/orderbook/) et [internal/alerts](internal/alerts/) | Carnet WebSocket et franchissements de seuil |
| [internal/portfolio](internal/portfolio/), [internal/buckets](internal/buckets/) et [internal/history](internal/history/) | Valorisation, poches, exécutions et capital |
| [internal/simulation](internal/simulation/) et [examples](examples/) | Courtier fictif, stratégies et exemples de rejeu |
| [internal/dashboard](internal/dashboard/), [internal/export](internal/export/) et [internal/localdata](internal/localdata/) | Rapports locaux et fichiers privés |
| [plugins](plugins/), [sdk/go](sdk/go/) et [internal/pluginmanager](internal/pluginmanager/) | Modules autonomes, protocole et gestion des approbations |
| [skills](skills/README.fr.md), [strategies](strategies/README.fr.md) et [new-features-gpt](new-features-gpt/) | Guides d’analyse et de recherche, cahier des charges Spot |
| [scripts](scripts/) et [packaging](packaging/) | Compilation et extensions |

<a id="roadmap"></a>
## Suivi du développement

Le [suivi du développement](SUIVI_DEV.md) regroupe les fonctionnalités, les validations et les décisions en attente. Les modes de marge et l’ouverture de futures à échéance restent à arbitrer dans EXT-07.

## Intégration continue

La [CI](.github/workflows/ci.yml) ignore les envois et les PR qui modifient uniquement les README de la racine et de `scripts/`, `SUIVI_DEV.md` ou `CHANGELOG.md`. Les guides livrés avec les plugins restent contrôlés. Elle vérifie le formatage, les modules, vet, le lint et les accès concurrents sur le cœur, le SDK et les plugins, puis compile six cibles. Depuis une copie propre, avec la version de Go indiquée dans `go.mod` et golangci-lint v2, lancer `scripts/ci/check.sh`. Les versions et empreintes des outils Linux amd64 figurent dans [tools.lock](scripts/ci/tools.lock).

Le [workflow de sécurité](.github/workflows/security.yml) recherche les secrets et vulnérabilités Go et exécute CodeQL sur les PR, sur main et chaque jour. La [politique de sécurité](SECURITY.md) décrit les contrôles et le signalement confidentiel.

Depuis une copie propre sous Linux amd64, utiliser `scripts/ci/package.sh --snapshot` avec Go, Node 24, GoReleaser, Syft, Trivy, jq, zip, unzip et dpkg-deb. Les fichiers dans `build/packages/` comprennent le cœur, quatre extensions MCPB, six archives portables regroupant le cœur et tous les plugins, un inventaire CycloneDX et les empreintes. Le [script de distribution](scripts/ci/package.sh) compare chaque exécutable du cœur et des plugins aux fichiers analysés par Trivy et contrôle la liste finale des fichiers publiables. Il refuse de remplacer les répertoires de sortie et ne publie rien.

### Publier une version

Pour les PR contrôlées et les lancements manuels, la CI teste l’installation et la restauration avec une distribution temporaire. Ces fichiers disparaissent avec l’environnement de test. Fusionner une PR ne publie aucun binaire. Seul un tag de version tel que `v1.0.0-beta.1` sur un commit de l’historique de `main` déclenche la [publication](.github/workflows/release.yml). Le tag détermine la version du cœur. Les plugins gardent leur version propre. Les tags avec un suffixe de préversion créent une préversion GitHub.

Si la version existe déjà, [le script de publication](scripts/ci/publish.sh) ajoute uniquement les fichiers manquants. Il conserve les notes et s’arrête si un fichier diffère ou si son empreinte est invérifiable.

La publication attend les contrôles de qualité, de sécurité et de distribution. Elle vérifie les empreintes, atteste les fichiers et joint les fichiers à une version GitHub avec ses notes générées. Elle ne déclenche aucune installation ni aucun déploiement. Voir [CHANGELOG.md](CHANGELOG.md) pour la migration.

## Licence

Le cœur, le SDK Go, les exemples et les 22 projets de plugins du dépôt suivent la [licence MIT](LICENSE). Chaque compilation pour une plateforme inclut `LICENSE` à côté du binaire. Les extensions de bureau et les archives ZIP des plugins contiennent aussi une copie.

Les neuf plugins d’analyse et les quatre plugins de recherche adaptent des travaux de [claude-trading-skills](https://github.com/tradermonty/claude-trading-skills). Tous les fichiers `LICENSE` sont identiques à la licence MIT de la racine au nom d’Amine Tamdy. [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md) conserve la mention de TraderMonty et les conditions MIT d’origine pour les contenus adaptés, guides compris. Les paquets des 13 portages contiennent les deux fichiers. Les conserver ensemble lors de la redistribution.
