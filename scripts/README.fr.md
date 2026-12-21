# Déployer okx-mcp et gérer ses plugins

[English](README.md) · **Français** · [Documentation du projet](../README.fr.md#installation)

Exécuter les commandes dans **Bash depuis la racine du dépôt**, là où se trouvent `go.mod`, `plugins/` et `scripts/`. Depuis `scripts/`, commencer par `cd ..`. Utiliser la version de Go indiquée dans [go.mod](../go.mod). Le déploiement nécessite `tar` et `sha256sum` ou `shasum`. Les scripts de compilation des plugins utilisent `sed` et `sha256sum`. La création de ZIP nécessite aussi `unzip`. Go peut télécharger des dépendances lors de la première compilation.

[Déployer okx-mcp depuis les sources](#déployer-okx-mcp-depuis-les-sources) · [Compiler tous les plugins en une commande](#compiler-tous-les-plugins) · [Installer les plugins compilés](#installer-les-plugins-compilés)

## Versions portables

Dès la version 1.0.1-beta, extraire une seule archive authentifiée `tar.gz` ou ZIP pour le système et le processeur. Le cœur se trouve dans `okx-mcp/bin/` et tous les plugins sous `okx-mcp/plugins/`. Pour la version 1.0.0-beta.1, il faut encore un ZIP par plugin. Consulter le [guide d’installation](../README.fr.md#installation) pour les empreintes, la sélection et la restauration.

Ces simulations s’exécutent depuis le dossier extrait sous Linux ou macOS. L’installation fonctionne sans Go. Choisir un nouveau répertoire pour la première installation.

```bash
./install.sh --all --prefix "$HOME/okx-portable" --dry-run
./install.sh --plugins count-samples,technical-analyst --prefix "$HOME/okx-portable" --dry-run
```

Sous Windows, extraire dans un nouveau dossier, utiliser `bin\okx-mcp.exe` et définir `OKX_PLUGINS_DIR` avec le chemin absolu de `plugins`. Conserver le dossier précédent pour la restauration.

## Déployer okx-mcp depuis les sources

[`deploy.sh`](deploy.sh) compile le serveur depuis le dépôt courant, y compris les changements locaux. Il prend en charge Linux et macOS sur amd64 et arm64. Utiliser une copie des sources de confiance. La simulation compile un binaire temporaire, vérifie sa version et l’aide des plugins puis affiche la destination (`~/.local/bin/okx-mcp` par défaut). Elle ne crée pas le répertoire cible.

```bash
scripts/deploy.sh --dry-run
```

Pour remplacer le binaire partagé après vérification, lancer les commandes suivantes. Donner le même chemin absolu aux clients MCP concernés et les redémarrer manuellement.

```bash
scripts/deploy.sh
"$HOME/.local/bin/okx-mcp" --version
"$HOME/.local/bin/okx-mcp" help plugins
```

Le script crée une archive locale temporaire et utilise [`install.sh`](install.sh) pour vérifier son empreinte et remplacer le binaire. Il conserve une sauvegarde `okx-mcp.previous` dans le même dossier. Une nouvelle exécution avec un binaire identique préserve la sauvegarde, même si plusieurs révisions portent le même numéro de version.

**Retour arrière** — si une sauvegarde existe, la restauration la déplace à la place du binaire courant. Redémarrer les clients après la restauration.

```bash
scripts/deploy.sh --rollback --dry-run
scripts/deploy.sh --rollback
```

Pour une autre destination, ajouter `--bin-dir "/chemin/absolu/bin"` à chaque commande, y compris pour la restauration. Le script laisse `dist/`, les réglages RO/RW, les identifiants et les approbations intacts. Il ne démarre aucun serveur. L’[installation des plugins](#installer-les-plugins-compilés) et l’[installation d’une version publiée](../README.fr.md#installer-une-version-publiée) sont décrites séparément.

Pour tester le déploiement dans un répertoire temporaire, utiliser [`scripts/ci/test-deploy.sh`](ci/test-deploy.sh).

## Compiler un plugin

[`build-plugin.sh`](build-plugin.sh) attend exactement deux arguments. **Indiquer l’identifiant du plugin et le chemin absolu du répertoire parent.** Le script ajoute lui-même l’identifiant au chemin.

```bash
scripts/build-plugin.sh count-samples "$PWD/build/local-plugins"
```

| Argument | Exemple | Signification |
|---|---|---|
| 1. Identifiant du plugin | `count-samples` | Nom du répertoire source dans [plugins/](../plugins/). Saisir `count-samples` sans le préfixe `plugins/`. |
| 2. Répertoire parent | `"$PWD/build/local-plugins"` | Répertoire que la CLI va parcourir. Le script le crée si nécessaire. Le sous-répertoire `count-samples/` doit être absent. |

Sous Linux ou macOS, le paquet complet se présente ainsi. Sous Windows, l’exécutable s’appelle `plugin.exe`.

```text
build/local-plugins/
└── count-samples/
    ├── plugin
    ├── manifest.json
    ├── VERSION
    ├── README.md
    ├── README.fr.md
    ├── SKILL.md
    └── LICENSE
```

Le script lit `VERSION` et `manifest.template.json` dans les sources du plugin. Il compile avec CGO désactivé, inscrit la plateforme et l’empreinte SHA-256 du binaire dans `manifest.json`, puis copie les guides et les mentions applicables. Conserver ces fichiers ensemble. Les 13 plugins adaptés incluent aussi `THIRD_PARTY_NOTICES.md`.

**Pour recompiler**, choisir un nouveau répertoire parent. Répéter la première commande produit l’erreur `File exists` pour protéger le paquet précédent. L’exemple suivant montre aussi comment ajouter un second plugin au même catalogue.

```bash
mkdir -p build
out=$(mktemp -d "$PWD/build/plugins.XXXXXXXX")
scripts/build-plugin.sh count-samples "$out"
scripts/build-plugin.sh weekly-performance-digest "$out"
go run ./cmd/okx-mcp plugins list -plugins-dir "$out"
```

## Vérifier et exécuter l’exemple

Après la première compilation, inspecter le paquet sans l’exécuter. Ces commandes utilisent la CLI du dépôt et laissent le binaire installé intact.

```bash
parent="$PWD/build/local-plugins"
go run ./cmd/okx-mcp plugins list -plugins-dir "$parent"
go run ./cmd/okx-mcp plugins validate count-samples -plugins-dir "$parent"
go run ./cmd/okx-mcp plugins help count-samples -plugins-dir "$parent"
```

Sur une plateforme compatible, les résultats attendus sont `Compatible` et `Valid`. Un nouveau paquet apparaît avec le statut `Disabled`. La compilation et la validation ne lui donnent aucune autorisation.

Pour essayer tout le cycle avec une configuration temporaire, exécuter ce bloc autonome. Examiner les [sources de la démonstration](../plugins/count-samples/main.go) avant de l’approuver. Sous Linux, l’exécution nécessite `/usr/bin/prlimit`. Le sous-shell supprime ses fichiers temporaires à la sortie.

```bash
(
  set -eu
  tmp=$(mktemp -d)
  trap 'rm -r -- "$tmp"' EXIT
  export OKX_CONFIG_DIR="$tmp/config" OKX_PLUGINS_DIR="$tmp/plugins"
  go build -o "$tmp/okx-mcp" ./cmd/okx-mcp
  scripts/build-plugin.sh count-samples "$OKX_PLUGINS_DIR"
  "$tmp/okx-mcp" plugins validate count-samples
  "$tmp/okx-mcp" plugins enable count-samples
  "$tmp/okx-mcp" plugins test count-samples
  printf '%s\n' '{"samples":[1,null,[2,3]]}' |
    "$tmp/okx-mcp" plugins run count-samples -input -
  "$tmp/okx-mcp" plugins disable count-samples
)
```

`test` et `run` renvoient tous deux `{"count":3}`. Le tableau imbriqué compte pour un élément. `plugins enable` approuve un exécutable local qui dispose des droits de l’utilisateur. Cette commande n’active pas le trading et ne demande aucun identifiant OKX. Pour vérifier aussi le refus d’exécution avant approbation, lancer [`scripts/test-plugin.sh`](test-plugin.sh).

## Compiler tous les plugins

[`build-all-plugins.sh`](build-all-plugins.sh) détecte chaque module `plugins/*/go.mod` et appelle `build-plugin.sh` pour chacun. Depuis la racine, lancer le script sans argument pour créer tous les paquets de la plateforme actuelle dans `build/all-plugins/`.

```bash
scripts/build-all-plugins.sh
go run ./cmd/okx-mcp plugins list -plugins-dir "$PWD/build/all-plugins"
```

Chaque paquet se trouve dans son propre répertoire, par exemple `build/all-plugins/count-samples/`. Les nouveaux plugins apparaissent avec le statut `Disabled`. Le script ne les exécute pas et ne modifie aucune approbation.

**Pour recompiler ou choisir la destination**, passer un seul argument, le chemin absolu du répertoire parent. Le script vérifie les conflits avant de compiler. Si un sous-répertoire portant le nom d’un plugin existe déjà, il s’arrête. Si une compilation échoue, aucun paquet de ce lot n’est copié dans la destination.

```bash
(
  set -eu
  mkdir -p build
  out=$(mktemp -d "$PWD/build/all-plugins.XXXXXXXX")
  scripts/build-all-plugins.sh "$out"
  go run ./cmd/okx-mcp plugins doctor -plugins-dir "$out"
)
```

Pour compiler tous les plugins pour Windows ARM64, choisir une sortie distincte. Vérifier les paquets sur la machine cible.

```bash
GOOS=windows GOARCH=arm64 scripts/build-all-plugins.sh "$PWD/build/windows-arm64"
```

## Installer les plugins compilés

Depuis la racine du dépôt, utiliser [`install-all-plugins.sh`](install-all-plugins.sh) après la [compilation](#compiler-tous-les-plugins). Si `build/all-plugins/` contient déjà les paquets de la machine, passer directement à la simulation. Le script utilise Go et la CLI du dépôt. Il laisse le binaire installé en place.

```bash
go run ./cmd/okx-mcp config paths -json
scripts/install-all-plugins.sh --dry-run
```

Vérifier `plugins_dir` et `plugins_file` avec la même configuration que le serveur MCP. Sous Linux, la destination habituelle est `~/.local/share/okx-mcp/plugins/`. Pour changer la destination, utiliser `--plugins-dir` ou définir `OKX_PLUGINS_DIR`. L’option a priorité. Pour changer la source, utiliser `--from`. Les deux chemins doivent être absolus.

**Installer tout le lot** après vérification des chemins et de la provenance des paquets.

```bash
scripts/install-all-plugins.sh
go run ./cmd/okx-mcp plugins doctor
go run ./cmd/okx-mcp plugins list
```

**Pour installer un seul plugin**, remplacer l’installation du lot par les deux commandes suivantes. Le chemin donné à `-from` désigne le dossier qui contient `count-samples/`.

```bash
go run ./cmd/okx-mcp plugins install count-samples -from "$PWD/build/all-plugins" -dry-run
go run ./cmd/okx-mcp plugins install count-samples -from "$PWD/build/all-plugins"
```

L’installation vérifie les manifestes, les empreintes des exécutables, les schémas et la compatibilité. Avec `--json`, chaque `action` vaut `install` (nouveau paquet désactivé), `unchanged` (même manifeste et même exécutable) ou `different` (paquet local conservé même à version égale). Un paquet invalide ou un conflit de chemins bloque le lot. Les approbations sont conservées. Si une ancienne approbation s’applique encore à un paquet retiré, examiner son identifiant puis révoquer cette approbation avec `plugins disable ID` avant de réessayer.

## Rendre un plugin disponible dans un client MCP

Le serveur doit prendre en charge les plugins. Si `okx-mcp help plugins` échoue, utiliser la CLI du dépôt pour les vérifications et mettre à jour le serveur avant de lui demander de charger les plugins.

1. Examiner le paquet installé avec `okx-mcp plugins doctor` puis `okx-mcp plugins help ID`. Remplacer `ID` par le nom réel. Pour un plugin de confiance, utiliser `okx-mcp plugins enable ID` puis `okx-mcp plugins test ID`. Un changement de chemin ou de manifeste exige une nouvelle vérification.
2. Appeler `refresh_plugins` puis `list_plugins` dans le client MCP ou redémarrer le serveur. Voir [la gestion des plugins locaux](../README.fr.md#plugins-locaux).

## Créer les ZIP d’un plugin

Pour la distribution, [`package-plugin.sh`](package-plugin.sh) lance les tests du module et `go vet`, puis produit six ZIP pour Linux, macOS et Windows en amd64 et arm64. **Son deuxième argument désigne le nouveau répertoire de sortie lui-même.** Le script le crée et y place directement les ZIP et `SHA256SUMS`.

```bash
(
  set -eu
  mkdir -p build
  out=$(mktemp -d "$PWD/build/release.XXXXXXXX")
  scripts/package-plugin.sh count-samples "$out/archives"
  cd "$out/archives"
  sha256sum -c SHA256SUMS
  unzip -l count-samples-*-linux-amd64.zip
)
```

Chaque ZIP contient déjà un répertoire portant l’identifiant du plugin. Après vérification de la provenance et de l’empreinte, extraire uniquement le ZIP de la plateforme voulue dans `plugins_dir`. Éviter de créer deux sous-répertoires successifs portant le même identifiant.

## Dépannage

| Symptôme | Vérification |
|---|---|
| `Usage: scripts/build-plugin.sh …` | Fournir les deux arguments. Utiliser `"$PWD/build/local-plugins"` pour obtenir un chemin absolu. L’identifiant commence par une lettre minuscule et contient au maximum 63 caractères parmi les minuscules, chiffres et tirets. |
| `No such file or directory` | Vérifier le nom du plugin avec `ls plugins`. Conserver le [SDK Go](../sdk/go/README.fr.md) dans le dépôt. |
| Catalogue vide | Passer le répertoire parent à `-plugins-dir`. Le dossier des sources et le sous-dossier du plugin ne correspondent pas à la structure recherchée. |
| `Incompatible` | Comparer `go env GOOS GOARCH`, la plateforme du manifeste, le protocole et la version du cœur affichée par `plugins list`. |
| `Disabled` après recompilation | Examiner le paquet installé et approuver cette copie précise. Une empreinte seule ne prouve pas l’identité de l’auteur. |

## Autres scripts

| Script | Fonction |
|---|---|
| [build.sh](build.sh) | Compile le cœur pour six cibles. Déplace un éventuel `dist/` existant sous `build/previous-*/`. |
| [package-mcpb.sh](package-mcpb.sh) | Utilise les binaires dans `dist/`, Bash 4 ou plus récent, Node.js et npx pour créer quatre extensions de bureau. |
| [install.sh](install.sh) | Installe le cœur à partir d’une archive portable vérifiée ou restaure le binaire précédent. Voir [l’installation](../README.fr.md#installation). |
| [ci/check.sh](ci/check.sh) et [ci/modules.sh](ci/modules.sh) | Vérifient le formatage, le lint, les tests et l’intégrité des modules ou exécutent une commande sur tous les modules. |
| [ci/tools.sh](ci/tools.sh) | Télécharge dans `$RUNNER_TEMP/okx-tools` les outils Linux amd64 dont les empreintes figurent dans [tools.lock](ci/tools.lock). |
| [ci/package.sh](ci/package.sh) et [ci/test-install.sh](ci/test-install.sh) | Produisent la distribution complète depuis une copie propre sous Linux amd64, puis testent l’installation et la restauration dans un répertoire temporaire. Voir [l’intégration continue](../README.fr.md#intégration-continue). |
