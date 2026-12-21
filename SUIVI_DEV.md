# Suivi du développement OKX MCP

[Documentation](README.fr.md) · [English](README.md) · [Simulation Spot](README.fr.md#simulation-spot-hors-ligne) · [Cahier des charges](new-features-gpt/strategie_scalping_ia_okx.md)

[Corrections et extensions](#corrections-et-extensions-issues-de-la-revue-okx-trading) · [Migration des modules Python vers Go](#migration-des-modules-python-vers-go) · [Fonctionnalités encore absentes](#fonctionnalités-encore-absentes) · [Nouvelles fonctionnalités envisageables](#nouvelles-fonctionnalités-envisageables) · [Journal de validation](#journal-de-validation)

## Corrections et extensions issues de la revue okx-trading

Branche `feature/distribution-config-news` à partir de `7950845`. Sources : [bugs relevés](BUGS_A_CORRIGER.md) et [proposition d’extensions](PROPOSITION-PLUGINS.md) du 21 décembre 2026. Deux agents développent dans ce dépôt, jamais en même temps : relire cette section et le journal avant chaque étape, et y noter l’état avant de rendre la main. Un commit par identifiant. Aucun ordre réel : tests sur doublures, fichiers fictifs ou données publiques.

### Bugs

- [x] **B01** · Les requêtes d’actualités classent les événements du plus récent au plus ancien avant d’appliquer la limite. Le calendrier liste l’échéance la plus proche en premier.
- [x] **B02** · Rapprochement des actifs au-delà des 14 tickers, base de la paire retenue plutôt que la devise de cotation. Les actifs demandés par la requête complètent la liste, sans option de configuration supplémentaire.
- [x] **B03** · `since_ms` documenté comme heure de disponibilité. Ajout des filtres de publication `published_since_ms` et `published_before_ms`.
- [x] **B04** · Parcours position-sizer puis pre-trade-discipline-gate cohérent : entrées facultatives de régime et de coupe-circuit, état GO atteignable.
- [x] **B05** · backtest-expert : `slippage_tested` lu dans l’entrée, durée de test décimale.
- [x] **B06** · Erreurs de plugin structurées : code et chemin du champ, sans recopie des données.
- [x] **B07** · Schémas complets pour trade-hypothesis-ideator et trader-memory-core.
- [x] **B08** · trade-performance-coach n’écrit plus « aucune violation » à côté d’un verdict `RULE_VIOLATION`.
- [x] **B09** · drawdown-circuit-breaker : égalités d’horodatage traitées de façon prudente.
- [x] **B10** · signal-postmortem : relation entre `false_positive` et `false_positive_severe` explicite.

### Suggestions

- [x] **S01 · QW-2** · `okx-mcp risk show` et `risk rebase -confirm`, en CLI seulement, avec journal.
- [x] **S02** · Référence `closes` pour les achats de clôture. Accepté par okx-trading avec conditions : vente Spot exécutée, même compte et même paire, moins de 90 jours ; achats cumulés bornés en valeur par le produit net de frais ; plafond par ordre et blocage à −15 % inchangés ; refus journalisés ; lien gardé pour PL-08.
- [x] **S03** · Modèle binaire de `calculate_spot_profitability` marqué comme illustratif.
- [x] **S04** · Test de non-régression du plafond repris dans les instructions du serveur.

### Extensions

Ordre de réalisation du [§11 de la proposition](PROPOSITION-PLUGINS.md#11-ordre-de-réalisation-proposé-révisé). Les identifiants PL et QW sont ceux de la proposition.

| Phase | Contenu | État |
|---|---|---|
| P1 | Bougies 4H, 1D et `1d_okx` ; plugin `plan-builder` (PL-06) ; `get_fee_rates` (PL-11) ; QW-1 instance démo ; QW-3 expiration de clé | Validé localement ; `get_fee_rates` à vérifier sur le compte démo |
| P2 | PL-15 : magasin SQLite, import des caches, lecture traversante, squelette du démon | Validé localement : magasin, lecture traversante des bougies, commandes `data`, démon de collecte publique. Les carnets restent en fichiers ; avoirs, ordres et exécutions arrivent avec P3 |
| P3 | PL-08 étiquettes et journal d’ordres (avec le lien vente-rachat du registre `closes`), PL-09 `reconcile`, PL-10 valeur et argent mis | En cours, décisions ci-dessous : PL-08 validé localement (journal, étiquettes, `get_order_journal`, `get_strategy_pnl`, `journal label`) ; PL-09 validé localement (`reconcile_orders`, `okx-mcp reconcile`) ; PL-10 validé localement (`get_equity_report`, `okx-mcp value`). Non installé |
| P4 | PL-01 données pour plugins, PL-02 `range-scanner`, PL-13 déblocages de tokens | Validé localement (PL-01, PL-13, PL-02), non installé |
| P5 | PL-03 service `watch`, PL-04 détecteurs intégrés (clôture quotidienne `1d` ou `1d_okx` choisie par règle), PL-07 étape 1 (exécutions en lecture seule) | À faire |
| P6 | PL-05, PL-12, PL-14 ; PL-07 étape 2 (ordres de suite automatiques) | **Reporté** : PL-07 étape 2 refusée pour l’instant, voir les décisions |

#### Décisions okx-trading du 21 décembre 2026

- **S02** accepté avec conditions, réalisé : vente Spot exécutée, même compte et même paire, moins de 90 jours ; valeur cumulée des rachats bornée par le produit net de frais ; plafond par ordre et blocage des achats inchangés ; refus journalisés ; lien conservé pour PL-08.
- **P6, PL-07 étape 2** (ordres de suite automatiques) : non pour l’instant. Faire d’abord tourner P5 (lecture des exécutions, sans ordre) 2 à 4 semaines pour mesurer les rachats ratés ou tardifs. Si une vraie perte apparaît, périmètre minimal à rediscuter : rachats T seulement, une seule suite par ordre, budget par jour, pause, essai sur le compte démo d’abord.
- **B04** accepté ; AUD-04 annoté plutôt que réécrit. Le contrôle reconnaît désormais un achat qui referme une vente (`closes`, version 1.2.0).
- **backtest-expert** : minimum de 5 ans conservé. Tout changement de règle passe par l’accord d’okx-trading, chiffres à l’appui.
- **`get_fee_rates`** accepté, sous réserve d’un test sur le compte démo une fois le binaire installé. Le test vérifie le signe : un coût positif d’environ +8 points de base pour les ordres en attente et +10 pour les ordres immédiats. Si c’est bon, okx-trading remplace le taux de 0,1 % codé en dur dans `tiers.py`.
- **Bougies quotidiennes** : `1d` reste le jour UTC par défaut ; ajout de `1d_okx` (clôture 16:00 UTC), jamais mélangé dans le cache, heure de clôture dans chaque réponse. En P5, choix de clôture par règle de surveillance. Les règles d’okx-trading ne passent pas au jour UTC.
- **QW-3** (suivi local du dernier usage de la clé) accepté.

#### Décisions P3 validées le 21 décembre 2026

- **Étiquettes.** Paramètre `tag` facultatif sur les outils d’ordre. L’étiquette complète du journal (`T-ARB-4`, `S-20261216-SOL-12`) est la référence ; OKX reçoit sa forme compacte (lettres et chiffres, 16 au plus : `TARB4`, `S20261216SOL12`), simple repère dans l’app.
- **Étiquetage rétroactif.** Commande locale numéro d’ordre → étiquette (et lien `closes`) qui ne modifie que le journal, jamais OKX, pour les ordres ouverts ou exécutés avant P3. okx-trading la remplit depuis `state.json`.
- **Trois appels signés en lecture seule** : `asset/deposit-history`, `asset/withdrawal-history`, `trade/orders-history-archive`. Seuls la monnaie, le montant, la date et l’état sont conservés, jamais les adresses ni les identifiants de transaction. La première détection est comparée aux versements déclarés de `state.json` avant que le calcul ne s’appuie dessus : les achats P2P ou par carte n’apparaissent pas dans l’historique des dépôts (OKX les range dans les mouvements Funding, appel non retenu) et restent des versements déclarés.
- **Collecte à la demande** (outils, CLI, check-ins de 4 h) ; le démon reste sans clé jusqu’à P5.
- **Échec d’écriture du journal** : refus des ordres qui ouvrent ou augmentent une position, comme le registre `closes` ; jamais de blocage d’un stop, d’une réduction, d’une clôture ou d’une annulation. L’échec est noté et rattrapé à la synchronisation suivante.

## Distribution, configuration et actualités

Branche `feature/distribution-config-news` depuis `0110def`. Cœur `1.0.1-beta`, puis `1.1.0-beta` avec P2 et P3 (V02), nouveaux plugins d’actualités `1.0.0-beta`. Les 14 versions déjà publiées restent inchangées. Un commit local par étape, tests isolés et documentation bilingue. Pas de publication, déploiement réel ni activation de trading.

### Socle

- [x] **V01** · Mettre à jour la version du cœur et vérifier les compatibilités.
- [x] **C01** · Configuration JSON facultative, typée, par commande. Priorité aux options explicites, puis à l’environnement, au fichier et aux valeurs intégrées. Exclure les secrets.
- [x] **C02** · Exemple complet généré, validation hors ligne, chemins et documentation des options.

### Distribution

- [x] **R01** · Contrat de distribution pour six couples système et architecture. Seize fichiers publics, deux niveaux de contrôle SHA-256.
- [x] **R02** · Regrouper les plugins dans chaque archive portable sans perdre la compilation individuelle.
- [x] **R03** · Manifeste des versions, empreintes internes et guides.
- [x] **R04** · Installation sélective, simulation et mise à jour sans approbation implicite.
- [x] **R05** · Désinstallation et restauration des fichiers gérés.
- [x] **R06** · CI, inventaire et contrôles de sécurité des exécutables et des archives.
- [x] **R07** · Validation des six distributions et guide de migration.

### Actualités

Les anciens codes N01 à N09 du chantier précédent sont distincts des étapes NEWS-N ci-dessous.

- [x] **NEWS-N00** · Contrats JSON, chronologie et séparation collecte réseau / plugins hors ligne.
- [x] **NEWS-N01** · SQLite local, migrations et historique des révisions.
- [x] **NEWS-N02** · Collecteur Go indépendant, contrôle des sources et limites de requêtes.
- [x] **NEWS-N03** · Annonces publiques OKX et pagination.
- [x] **NEWS-N04** · Flux officiels RSS et calendrier des événements futurs.
- [x] **NEWS-N05** · Normalisation, déduplication et provenance.
- [x] **NEWS-N06** · Identification des actifs et gestion des ambiguïtés.
- [x] **NEWS-N07** · Typologie des événements et degré de confirmation.
- [x] **NEWS-N08** · Plugin `news-impact-analyzer`, sentiment et impact potentiel.
- [x] **NEWS-N09** · Prix, volumes et comparaison au marché avant et après événement.
- [x] **NEWS-N10** · Plugin `news-event-backtester` sans données futures.
- [x] **NEWS-N11** · Statistiques et contrôle de la qualité des échantillons.
- [x] **NEWS-N12** · Plugin `news-market-strategy`, scénarios et abstention.
- [x] **NEWS-N13** · Analyse des positions en lecture seule.
- [x] **NEWS-N14** · Réallocation, frais, glissement et seuils de rachat.
- [x] **NEWS-N15** · Alertes et surveillance périodique.
- [x] **NEWS-N16** · CLI et outils MCP de consultation.
- [x] **NEWS-N17** · Tableau de bord HTML.
- [x] **NEWS-N18** · Validation hors ligne en paper trading.
- [x] **NEWS-N19** · Audit de sécurité, tests et documentation finale.

**Migration G00 à G15 · Validée le 20 décembre 2026** — **13/13 modules portés** sur `feature/skills-go`, créée depuis `main` après la [fusion de la PR nº 1](https://github.com/atam84/okx-mcp/pull/1) (`e7fbe7a`).

## Intégration continue et distribution

Branche `feature/ci-cd` créée depuis `7a129e0` après la [fusion nº 3](https://github.com/atam84/okx-mcp/pull/3). Les essais locaux se déroulent sans compte OKX, sans publication ni déploiement.

- [x] **CI01** · Contrôler le formatage, les 16 modules, le lint, les tests avec détection de concurrence et les six compilations.
- [x] **CI02** · Scanner les dépendances, les secrets et le code sur PR et chaque jour. Configurer Dependabot.
- [x] **CI03** · Produire les archives, DEB, RPM, MCPB, ZIP des plugins, inventaire logiciel et sommes de contrôle. Vérifier installation et retour arrière.
- [x] **CI04** · Réserver la publication GitHub Releases aux tags validés, attester les fichiers et afficher les badges dans les deux README.

**Nettoyage après fusion · T01 à T05 validées** — `feature/go-only-mit` part de la [PR nº 2 fusionnée](https://github.com/atam84/okx-mcp/pull/2). Les étapes suivantes sont locales.

- [x] **T01** · Remplacer les deux générateurs de backtest en conservant les scénarios (`8da56f2`).
- [x] **T02** · Porter le simulateur Spot et ses tests hors ligne (`dd6c18f`).
- [x] **T03** · Retirer la passerelle et les dépendances Python, conserver les guides anglais et les références JSON (`63daf73`).
- [x] **T04** · Appliquer la [licence MIT du projet](LICENSE) aux plugins et contrôler les mentions d’origine dans les archives.
- [x] **T05** · Unifier les fichiers `LICENSE` et distribuer les [mentions de tiers](THIRD_PARTY_NOTICES.md) séparément.

**Point de départ du 18 décembre 2026** · Branche `feature/okx-enhancements` · Base `64e4cef`

**Livré dans la branche** — [Scanner de liquidité Spot](README.fr.md#scanner-de-liquidité-spot) (N01), [bougies clôturées avec heure de référence commune](README.fr.md#bougies-ohlcv-spot) (F01, N03), [carnet Spot avec suivi WebSocket et rejeu](README.fr.md#carnet-spot-et-websocket) (F02, F21), [analyse de la profondeur et du glissement](README.fr.md#profondeur-et-glissement) (N02), [calculateur de rentabilité](README.fr.md#rentabilité-des-cycles-spot) (N04), [détection du régime de marché](README.fr.md#régime-de-marché-spot) (N05), [comptabilité du portefeuille fictif](README.fr.md#portefeuille-fictif-spot) (N07), [courtier fictif avec journal local](README.fr.md#courtier-fictif-et-journal-local) (N06) et [contrôles de risque du courtier fictif](README.fr.md#contrôles-de-risque-du-courtier-fictif) (N08). Le suivi continu du carnet concerne une paire à la fois. La commande [scan](README.fr.md#scanner-périodique-spot) surveille les paires choisies (F06).

**Développement des priorités moyenne et ultérieure** — [Rejeu Spot](README.fr.md#rejeu-des-stratégies-spot) · N09 cycle haussier · N10 cycle baissier · N11 backtest chronologique · N12 comparaison quotidienne · N13 modèle probabiliste · N14 [tableau de bord et alertes](README.fr.md#tableau-de-bord-et-alertes-de-simulation).

**Marchés dérivés** — F03 [intérêt ouvert](README.fr.md#intérêt-ouvert-des-contrats) et F04 [taux de financement](README.fr.md#taux-de-financement-des-perpétuels) sont disponibles en lecture seule sans clé.

**Bilan des listes F et N** — Les 24 fonctionnalités F et les 14 fonctionnalités N sont cochées. EXT-07 conserve deux sujets hors liste à arbitrer, les modes de marge et l’ouverture de futures à échéance. Les tests de modification du compte passent uniquement par des doublures locales.

**Bilan** — Les six fonctionnalités N09 à N14 sont validées en simulation. Les notifications F20 restent locales. Les automatisations F13 à F15 s’exécutent uniquement en simulation. F23 a été testé en mémoire, sans déploiement.

**Périmètre de l’étude** — Spot contre USDT, données publiques ou enregistrées, inventaire fictif, sans clé, emprunt, levier ni transmission d’ordre. Les outils de trading et de réglage du levier restent séparés du simulateur. Le critère de recherche est l’écart net face à la conservation des mêmes actifs avec les mêmes apports et retraits.

## Comment tenir ce fichier

- Utiliser un identifiant stable et un état parmi **À faire**, **En cours**, **Bloqué**, **Validé** et **À décider**. Pour un blocage, préciser la cause et la prochaine action.
- À chaque livraison, noter la date, l’identifiant, les tests exécutés et le commit ou la PR dans le journal. Mettre à jour le [README](README.md) dès qu’une commande, un outil ou son comportement change.
- Passer à **Validé** une fois le critère vérifié et la documentation à jour. Les priorités suivantes restent des propositions. Les noms des futurs outils MCP sont provisoires.
- Cocher chaque fonctionnalité lorsque le comportement décrit est validé. Les références entre parenthèses renvoient aux tâches techniques des lots 1 à 4. Lorsqu’une tâche couvre plusieurs cases, suivre son avancement une seule fois dans le tableau du lot.

## Migration des modules Python vers Go

**Objectif révisé le 20 décembre 2026** — Livrer les 13 analyses du [catalogue MCP](internal/mcpserver/skills.json) sous forme de plugins indépendants du cœur. Chaque plugin Go peut être compilé, testé, installé et mis à jour séparément. F24 passe désormais exclusivement par les plugins approuvés.

### Architecture et gestionnaire de plugins

- [x] **ARCH-01 · Architecture** — [Cœur et plugins locaux](README.fr.md#plugins-locaux) dans un monorepo. Un exécutable par plugin, avec tests, version et documentation propres.
- [x] **ARCH-02 · Protocole** — [JSON sur les flux standard](README.fr.md#protocole-des-exécutables), versionné indépendamment du cœur et des plugins.
- [x] **ARCH-03 · Métadonnées** — Manifeste par plugin, langage déclaré visible dans la colonne `LANGUAGE`, versions, compatibilité du cœur, plateforme, empreinte, permissions, schémas et exemples.
- [x] **ARCH-04 · Modèle de confiance** — Découverte sans exécution, approbation locale avant lancement, aucune clé ni autorité de trading, isolation à traiter avant toute ouverture aux plugins tiers.
- [x] **PLG-01 · Manifeste** — Vérifier les champs requis et les bornes de version. Distinguer langage et plateforme d’exécution.
- [x] **PLG-02 · Découverte** — Scanner les répertoires, signaler les doublons, vérifier compatibilité, intégrité et état sans lancer les exécutables.
- [x] **PLG-03a · Inventaire CLI** — `plugins list`, `scan`, `info`, aide, sortie JSON, emplacement configurable et visible dans `config paths`.
- [x] **PLG-03b · Exécution locale** — Diagnostic, validation, approbation, désactivation, autotests et exécution avec contrôle des schémas et limites de ressources.
- [x] **PLG-04 · MCP local** — Découverte au démarrage, rafraîchissement, description, aide, schémas et exécution autorisée. Maintenir la compatibilité F24.
- [x] **PLG-05 · SDK Go** — Partager le contrat et les tests de conformité entre plugins autonomes.
- [x] **PLG-06 · Démonstration** — Compiler un exemple indépendant sans accès réseau ni compte et tester son cycle de vie.
- [x] **PLG-07 · Distribution** — Construire et vérifier chaque paquet séparément pour les plateformes prises en charge.

### Préparation

- [x] **G00 · Référence Python** — Enregistrer hors ligne les entrées, résultats et rejets des 13 fonctions à partir de données fictives. Couvrir chaque exemple du catalogue, les cas limites et les entrées invalides. Fixer les dates, décrire les éventuels champs variables et justifier les tolérances numériques par champ. Conserver une comparaison exacte pour les décisions, seuils et tailles arrondies.

### Audits Python avant portage

Les références G00 décrivent le comportement existant. Pour chaque AUD, documenter la spécification, les hypothèses et les sources, vérifier indépendamment les calculs, unités, coûts, arrondis, seuils, données manquantes et éventuels biais temporels. Justifier toute correction avec un test de régression, puis actualiser les références concernées. Valider l’audit avant de commencer le plugin correspondant.

- [x] **AUD-01** · `crypto-regime-analyzer` avant G01.
- [x] **AUD-02** · `drawdown-circuit-breaker` avant G02.
- [x] **AUD-03** · `position-sizer` avant G03.
- [x] **AUD-04** · `pre-trade-discipline-gate` avant G04.
- [x] **AUD-05** · `signal-postmortem` avant G05.
- [x] **AUD-06** · `technical-analyst` avant G06.
- [x] **AUD-07** · `trade-performance-coach` avant G07.
- [x] **AUD-08** · `trader-memory-core` avant G08.
- [x] **AUD-09** · `weekly-performance-digest` avant G09.
- [x] **AUD-10** · `backtest-expert` avant G10.
- [x] **AUD-11** · `residual-edge-analyzer` avant G11.
- [x] **AUD-12** · `strategy-pivot-designer` avant G12.
- [x] **AUD-13** · `trade-hypothesis-ideator` avant G13.

### Analyse et gestion du risque

- [x] **G01 · `crypto-regime-analyzer`** — Reproduire le score pondéré, la couverture et la zone de marché. Tester les composantes absentes et les bornes des scores.
- [x] **G02 · `drawdown-circuit-breaker`** — Calculer les pertes, les séries et la recommandation de suspension. Vérifier les seuils personnalisés et le changement de jour UTC.
- [x] **G03 · `position-sizer`** — Calculer la taille et le risque en Spot et perpétuel. Vérifier les deux sens, le stop ou l’ATR, la valeur du contrat et l’arrondi au lot.
- [x] **G04 · `pre-trade-discipline-gate`** — Évaluer chaque candidat et la décision globale. Tester les preuves manquantes et les dépassements de risque, sans autoriser d’ordre.
- [x] **G05 · `signal-postmortem`** — Regrouper la précision et les rendements par source. Vérifier le signe des positions courtes et les résultats manquants.
- [x] **G06 · `technical-analyst`** — Reconstituer le diagnostic hebdomadaire, la confiance et les niveaux de retournement. Vérifier les deux directions, la date de référence et l’historique insuffisant.
- [x] **G07 · `trade-performance-coach`** — Reproduire le bilan d’une opération, le verdict et les règles de la séance suivante avec ou sans justificatifs.
- [x] **G08 · `trader-memory-core`** — Valider une thèse selon le [schéma](skills/trader-memory-core/schemas/thesis.schema.json) et renvoyer son identifiant sans sauvegarde. Tester les champs obligatoires et les statuts invalides.
- [x] **G09 · `weekly-performance-digest`** — Produire les comptages, gains et pertes réalisés et statistiques de la semaine fournie. Tester les semaines vides et les résultats nuls.

### Recherche

- [x] **G10 · `backtest-expert`** — Reproduire les scores, alertes et verdicts Spot et perpétuels. Vérifier les frais, le glissement, le financement et les coûts déjà inclus.
- [x] **G11 · `residual-edge-analyzer`** — Comparer les coefficients de régression et les diagnostics des résidus. Tester les séries mal alignées, les facteurs colinéaires et la limite de dix facteurs.
- [x] **G12 · `strategy-pivot-designer`** — Détecter la stagnation et reproduire la recommandation à partir des évaluations de G10. Vérifier les historiques courts et les seuils de déclenchement.
- [x] **G13 · `trade-hypothesis-ideator`** — Normaliser le contexte crypto, extraire les observations et classer les hypothèses fournies. Tester les entrées sans hypothèses et les fiches invalides.

### Intégration et livraison

- [x] **G14 · Plugins via MCP** — Relier les 13 plugins aux [outils locaux](internal/mcpserver/skills.go). Préserver `list_skills`, `configured`, les noms, les exemples et le contrat `name` / `data` → `name` / `result`. Documenter l’activation explicite et la transition pour `-skills-dir`. Vérifier le refus des noms inconnus, les limites de 256 Kio en entrée et 1 Mio en sortie, le délai de 10 s, l’annulation et un seul appel simultané. Garder ces outils hors du serveur mobile.
- [x] **G15 · Distribution modulaire** — Rejouer les 13 exemples via MCP stdio avec le cœur et les plugins installés séparément, sans Python ni dépôt. Vérifier aussi le cœur seul. Vérifier les compilations Linux, macOS et Windows, les paquets MCPB, l’aide, le manifeste et le README. Conserver les [mentions d’origine des guides d’analyse et de recherche](THIRD_PARTY_NOTICES.md). Examiner séparément le devenir des sources Python après validation des 13 portages.

**Fin de migration** — [Distribution modulaire vérifiée](README.fr.md#vérifier-la-distribution-modulaire). Aucune étape G restante. Après la fusion, T01 et T02 remplacent les simulations. T03 retire les commandes autonomes et la passerelle. Les [références JSON](internal/mcpserver/testdata/skills/) restent inchangées. Les compilations de contrôle sont temporaires. Aucune installation ni publication.

**Validation par étape** — Traiter les cases dans l’ordre. Pour chaque module, comparer les tests Go aux résultats de G00 et expliquer tout écart avant de cocher la case. Tester hors ligne sans clé, accès au compte, écriture dans les journaux ni ordre. Exécuter `go test ./...` et `go vet ./...`, puis `go test -race -count=1 ./...` et `go mod verify` pour l’intégration finale. Actualiser les README en anglais et en français si le comportement change, le compteur, la prochaine étape et le journal. Faire un commit local par étape.

## Fonctionnalités encore absentes

### Marché

- [x] **F01 · Bougies OHLCV multi-timeframes via MCP** — Consulter les prix d’ouverture, haut, bas, clôture et les volumes sur 1 min, 5 min et 1 h, avec indication des bougies clôturées. (MD-01)
- [x] **F02 · Carnet d’ordres** — Afficher plusieurs niveaux de prix et les quantités disponibles à l’achat et à la vente, avec l’heure du relevé. (MD-02)
- [x] **F03 · Open interest via MCP** — Consulter le volume de contrats encore ouverts par instrument dérivé, avec son unité et son évolution dans le temps. (EXT-02)
- [x] **F04 · Taux de financement via MCP** — Obtenir le taux de financement des contrats perpétuels, la prochaine échéance et les taux précédents. (EXT-02)
- [x] **F05 · Plus fortes hausses et baisses** — Classer les paires par variation de prix sur une période commune et filtrer par volume. (EXT-01)
- [x] **F06 · Scanner automatique de cryptomonnaies** — Examiner périodiquement les paires sélectionnées et signaler celles qui entrent ou sortent des critères définis. (SC-04, EXT-01)

### Analyse technique

- [x] **F07 · Indicateurs techniques via MCP** — Calculer RSI, MACD, EMA, bandes de Bollinger et ATR sur les bougies clôturées de la période choisie. (MD-01, MD-05, EXT-01)
- [x] **F08 · Supports et résistances automatiques** — Repérer les zones de prix testées à plusieurs reprises et indiquer leur distance au dernier prix. (MD-01, EXT-01)

### Trading

- [x] **F09 · Modification du levier** — Permettre de consulter puis de régler le levier d’un instrument compatible dans les limites autorisées. (EXT-07)
- [x] **F10 · Création de trailing stops** — Créer un stop suiveur avec un écart de suivi et un prix d’activation facultatif. (EXT-07)
- [x] **F11 · Ordres à déclenchement indépendants** — Définir un seuil de déclenchement et l’ordre à exécuter lorsqu’il est atteint, sans l’attacher à un ordre initial. (EXT-07)
- [x] **F12 · Ordres multiples (batch orders)** — Soumettre un lot d’ordres et restituer le résultat de chaque ordre, y compris en cas de rejet partiel. (EXT-07)
- [x] **F13 · DCA automatisé** — Programmer des achats réguliers avec une fréquence, un montant par achat et un budget total. (EXT-09)
- [x] **F14 · Grid trading** — Définir une grille de prix, répartir le capital entre les niveaux et suivre les achats et ventes associés. (EXT-09)
- [x] **F15 · Trading automatisé selon une stratégie** — Appliquer des règles d’entrée, de sortie et d’arrêt, puis journaliser les décisions et les exécutions. (EXT-09)

### Risque

- [x] **F16 · Blocage automatique selon le drawdown** — Suspendre les ordres qui augmentent le risque lorsque la baisse du capital dépasse le seuil défini, tout en permettant de réduire l’exposition. (EXT-08)
- [x] **F17 · Contrôles pré-trade obligatoires** — Vérifier le plan, la taille et le budget de risque avant chaque nouvelle entrée, puis consigner le motif de tout refus. (EXT-08)

### Performance

- [x] **F18 · Historique local au-delà de trois mois** — Archiver les exécutions du compte au fil des synchronisations, éliminer les doublons et signaler les périodes manquantes. (EXT-04)
- [x] **F19 · Courbe d’évolution du capital** — Tracer la valeur du compte dans le temps en distinguant la performance des apports et retraits. (EXT-04)

### Surveillance

- [x] **F20 · Alertes de prix et notifications** — Configurer des seuils par paire et notifier leur franchissement sans répéter la même alerte à chaque mise à jour. (EXT-05)
- [x] **F21 · WebSocket en temps réel** — Recevoir les mises à jour du marché en continu, détecter les interruptions et resynchroniser les données à la reconnexion. (MD-02)

### Interface et intégration

- [x] **F22 · Tableau de bord Web** — Consulter le portefeuille, les positions, les performances et les alertes depuis une interface Web. (EXT-05)
- [x] **F23 · Serveur MCP distant et accès mobile** — Permettre à un client mobile authentifié d’accéder à une sélection d’outils MCP depuis l’extérieur du poste local. (EXT-06)
- [x] **F24 · Accès aux 13 Skills via MCP** — Rendre les 9 modules d’analyse et les 4 modules de recherche appelables depuis le serveur avec des entrées et sorties documentées. (EXT-03)

## Nouvelles fonctionnalités envisageables

Ces propositions issues du [cahier des charges](new-features-gpt/strategie_scalping_ia_okx.md) concernent les données publiques et la simulation Spot. Les priorités reprennent celles de la proposition initiale.

### Priorité haute

- [x] **N01 · Scanner intelligent** — Filtrer les paires Spot USDT selon le volume, l’écart achat-vente et la liquidité disponible pour un montant donné. Expliquer chaque rejet. (SC-01 à SC-04)
- [x] **N02 · Analyse du carnet** — Estimer la profondeur, le prix moyen d’exécution et le glissement pour la taille demandée dans les deux sens. (MD-02, MD-03)
- [x] **N03 · Bougies multi-timeframes** — Aligner les bougies de 1 h pour le contexte, de 5 min pour la confirmation et de 1 min pour le déclenchement, sans utiliser de données futures. (MD-01, MD-05)
- [x] **N04 · Calculateur de rentabilité** — Calculer le gain net en USDT ou en unités, le seuil de rachat et l’espérance après frais et coûts d’exécution. (MD-04)
- [x] **N05 · Détection du régime de marché** — Identifier hausse, baisse, régime neutre ou choc à partir des EMA, du VWAP et du contexte BTC. Signaler les situations d’abstention. (MD-05)
- [x] **N06 · Portefeuille virtuel** — Simuler les ordres, les exécutions partielles, les frais et les soldes dans un journal local persistant, sans accès au compte. (SIM-01, SIM-02)
- [x] **N07 · Gestion intelligente du capital** — Répartir chaque actif entre socle protégé, capital disponible, réserve de rachat et gains isolés. Empêcher la réutilisation d’un montant réservé. (SIM-01)
- [x] **N08 · Gestion dynamique du risque** — Limiter la taille et les expositions corrélées, appliquer les plafonds de pertes et suspendre les nouvelles entrées fictives en cas d’incident. (SIM-03)

### Priorité moyenne

- [x] **N09 · Scalping haussier simulé** — Simuler un achat puis une revente à l’objectif, à l’invalidation ou à l’échéance et mesurer le résultat net en USDT. (SIM-04)
- [x] **N10 · Scalping baissier simulé** — Simuler la vente d’unités déjà détenues puis leur rachat avec le produit réservé. Mesurer le gain ou le déficit en unités du même actif. (SIM-04)
- [x] **N11 · Backtesting réaliste** — Rejouer chronologiquement les stratégies avec frais, glissement, latence, exécutions partielles et ordres non exécutés. (MD-03, SIM-02, SIM-04, SIM-06)
- [x] **N12 · Comparaison avec le HODL** — Comparer la valeur nette du portefeuille simulé à celle d’un témoin conservant les mêmes actifs initiaux, avec les mêmes flux externes aux mêmes dates. (SIM-05)

### Priorité ultérieure

- [x] **N13 · Modèle prédictif IA** — Estimer les probabilités d’exécution et de réussite, vérifier leur calibration et comparer les résultats aux règles simples sur des périodes inédites. (SIM-06)
- [x] **N14 · Tableau de bord et alertes de simulation** — Visualiser les cycles, les coûts et l’écart au témoin. Signaler les dépassements de risque, les interruptions de données et les écarts comptables. (SIM-03, SIM-05, EXT-05)

## Existant et écarts à combler

| Élément vérifié | Réutilisation possible | Limite actuelle |
|---|---|---|
| [Serveur MCP](internal/mcpserver/server.go) | 34 outils hors trading, 9 outils optionnels de trading et un réglage du levier à activation distincte | Le scanner MCP reste ponctuel. La commande locale `scan` assure la surveillance périodique |
| [Client marché Go](internal/okx/market.go) | Instruments, tickers groupés, prix, tailles au meilleur prix, volume coté et horodatage | Le scanner utilise uniquement le premier niveau |
| [Carnet WebSocket](internal/orderbook/) | Instantané et mises à jour du canal public `books`, contrôles de séquence, captures JSONL et relecture locale | La capture MCP est trop courte pour estimer le 95ᵉ centile sur 30 minutes. La commande de relecture accepte les enregistrements longs |
| [Simulateur Go](examples/scalping/main.go) | Préfiltre, frais, cycles en USDT ou unités, espérance et seuil d’équilibre | Relevés ponctuels, prix et probabilités saisis, aucune exécution historique simulée |
| [Analyse du carnet](internal/orderbook/analysis.go) | Profondeur, prix moyen, glissement, reliquat et écart sur deux simulations indépendantes | Les prix calculés incluent déjà le glissement. Les commissions et la latence restent à modéliser |
| [Calculateur MCP](internal/mcpserver/profitability.go) | Frais, gains nets, seuils d’équilibre des deux cycles et espérance | Prix fournis, exécutions complètes, probabilité hypothétique et aucun arrondi aux pas de marché |
| [Régime de marché](internal/mcpserver/regime.go) | EMA 20/50 horaires, VWAP glissant, confirmation sur deux clôtures de 5 min et contexte BTC | L’écart, la latence et les incidents sont fournis par l’appelant. Le rejeu permet une confirmation sur les bougies de 1 min fournies |
| [Portefeuille fictif](internal/simulation/portfolio.go) | Répartition par actif, réserves par cycle, gains isolés, flux externes et témoin passif | Chaque appel à `simulate_spot_portfolio` rejoue des mouvements nets fournis |
| [Courtier](internal/simulation/broker.go) et [journal](internal/simulation/journal.go) | Ordres limités fictifs, liquidité partagée, commissions, expiration et reprise par identifiant | Liquidité fournie par événement. Persistance via la commande `paper` uniquement. Pas de simulation de la file réelle |
| [Contrôles de risque](internal/simulation/risk.go) | Budgets, taille, groupes, pertes quotidiennes, baisse corrigée des flux, pause et arrêt d’urgence | Activation par `risk` à la création du scénario. Prix, incidents et soldes de rapprochement fournis par le scénario. Les contrôles du courtier fictif restent distincts de F16 et F17 |
| [Rejeu](internal/simulation/strategy.go) et [tableau de bord](internal/dashboard/) | Cycles, coûts, témoin passif, stress, évaluation prédictive et alertes | Les plans et la liquidité sont fournis. Le rapport HTML représente un rejeu terminé |
| [Poches du compte](internal/buckets/buckets.go) | Valorisation et suivi des catégories du portefeuille | Un actif du compte appartient à une seule catégorie. Le portefeuille fictif tient ses propres soldes séparément |
| [9 modules d’analyse](skills/) et [4 de recherche](strategies/) | Journal, limites de pertes, taille, contexte de marché et évaluation | Une fonction hors ligne par module via `run_skill`. Les contrôles obligatoires F16 et F17 sont en Go |
| [Historique Go](internal/mcpserver/candles.go) | Bougies intrajournalières 1 min, 5 min, 1 h via MCP | Le rejeu des bougies ne reconstitue pas la profondeur du carnet |

## 1. Scanner de liquidité public

| ID | État | Tâche | Critère de validation |
|---|---|---|---|
| SC-01 | Validé | Figer les cas du script dans des tests hors ligne et les inclure dans la collecte de tests | Les tailles 100, 500 et 2 000 USDT reproduisent les décisions du [tableau de référence](README.fr.md#lire-les-trois-résultats). Une entrée invalide ne déclenche aucun accès réseau |
| SC-02 | Validé | Ajouter les tailles au meilleur prix au [client Go](internal/okx/market.go) et croiser instruments et tickers | Seules les paires Spot USDT autorisées et actives avec règles connues sont admissibles. Aucun ajout d’URL privée ou publique nécessaire pour ce lot |
| SC-03 | Validé | Calculer en décimal le volume, l’écart en pb et le minimum des deux côtés en USDT | Parité avec SC-01, seuils inclus. Expliquer les rejets pour données manquantes, dupliquées, périmées, futures ou carnet croisé. Vérifier l’âge depuis le champ `ts`, même si le cache est récent |
| SC-04 | Validé | Exposer `scan_spot_liquidity` en lecture seule et documenter son contrat | Test MCP sans clé dans les deux modes du serveur. Une ligne par paire demandée avec heure UTC, mesures disponibles et motifs. Aucun appel privé. Une liste admissible vide est valide |

**Vérifications** — [Tests du simulateur Go](examples/scalping/main_test.go) · [Tests du scanner](internal/mcpserver/liquidity_test.go) · [Outils exposés par mode](internal/mcpserver/server_test.go) · [Routes autorisées inchangées](internal/okx/client_test.go)

**Cas de référence** — À 500 USDT, ETH échoue au premier niveau avec 914,47 USDT pour 2 500 exigés. À 100 USDT, le minimum descend à 500 et le même relevé passe. Tester séparément le cas où toutes les paires échouent et celui où aucune donnée n’est exploitable. Ne pas classer ensemble les trois exemples historiques désynchronisés.

## 2. Données de marché et calcul des coûts

| ID | État | Tâche | Critère de validation |
|---|---|---|---|
| MD-01 | Validé | Bougies OHLCV 1 min, 5 min et 1 h, avec historique local | Vérifier pagination, ordre UTC, doublons et lacunes. Toute décision ignore les bougies encore ouvertes à cet instant |
| MD-02 | Validé | Carnet de plusieurs niveaux et collecte WebSocket publique | Reconstituer un carnet depuis un instantané, bloquer la paire sur rupture de séquence et reprendre après resynchronisation. Rejouer le même flux hors ligne |
| MD-03 | Validé | Mesurer profondeur, stabilité de l’écart et glissement à la taille demandée | Sur un carnet connu, retrouver le prix moyen pondéré pour chaque sens et signaler la quantité impossible à exécuter |
| MD-04 | Validé | Rendre les deux cycles et l’espérance accessibles via un calculateur MCP hors ligne | Pour les paramètres du script, retrouver +4,040909 USDT, +0,04040909 unité, seuil de rachat 99,8001 et espérance −4 pb. Tester des frais asymétriques et un cycle déficitaire |
| MD-05 | Validé | Calculer EMA 20/50, VWAP et régime par paire avec contexte BTC | Sur séries figées, identifier hausse, baisse, neutre et choc sans utiliser de données futures. Données insuffisantes ou choc bloquent toute nouvelle entrée fictive |

## 3. Portefeuille fictif, risque et rejeu

| ID | État | Tâche | Critère de validation |
|---|---|---|---|
| SIM-01 | Validé | Distinguer socle protégé, capital libre, réserves de rachat et gains isolés | Une même crypto peut être répartie entre les poches. Aucun solde réservé ou protégé ne peut être dépensé deux fois. Le témoin reçoit les mêmes flux externes |
| SIM-02 | Validé | Créer un courtier local isolé et un journal persistant | Simuler latence, ordres partiels, expiration, frais par devise et arrondis sur les deux opérations. Rejouer un événement ou redémarrer ne modifie pas deux fois les soldes |
| SIM-03 | Validé | Appliquer les limites indépendamment de la stratégie | Tester taille, exposition corrélée, pertes journalières, baisse depuis le sommet, série de pertes et arrêt d’urgence. Bloquer les entrées en cas d’écart comptable tout en suivant les cycles ouverts |
| SIM-04 | Validé | Rejouer achat puis vente en hausse et vente puis rachat en baisse | Seuls les actifs autorisés et déjà disponibles peuvent être vendus. Tester objectif, invalidation, échéance, reliquat et rachat déficitaire. Journaliser aussi les abstentions |
| SIM-05 | Validé | Comparer chaque jour le portefeuille fictif au témoin et à un achat programmé à budget égal | Afficher courbes, écart net, unités par actif, frais, glissement, pertes maximales et refus. Exprimer le résultat en USD uniquement si un taux horodaté est disponible |
| SIM-06 | Validé | Évaluer les règles simples puis un éventuel modèle prédictif | Séparer chronologiquement entraînement, calibration et test final. Mesurer l’effet des délais, des coûts et des non-exécutions. Publier les résultats par régime, y compris si aucun modèle ne surpasse le témoin |

SIM-01 rejoue les mouvements fournis en mémoire. SIM-02 ajoute le calcul des exécutions et le rejeu persistant. SIM-03 contrôle les entrées fictives lorsque le scénario définit `risk` dans `paper`, et systématiquement dans `backtest`. N11 couvre le rejeu et la sensibilité aux coûts. N13 évalue deux modèles probabilistes sur périodes distinctes. Le rejeu réaliste de SIM-04 demande les données de MD-01 à MD-03, les règles de MD-05 et les contrôles de SIM-01 à SIM-03. Une simulation continue sur flux public vient après la validation du rejeu. Aucune étape ne bascule automatiquement vers un compte réel.

## 4. Autres fonctionnalités à arbitrer

Ces demandes restent dans la liste générale du projet, indépendamment de l’étude Spot.

| ID | État | Fonctionnalités | Livraison et limites |
|---|---|---|---|
| EXT-01 | Validé | Plus fortes hausses et baisses, scanner périodique, RSI, MACD, bandes de Bollinger, ATR, supports et résistances | [Classement Spot USDT sur 24 h](README.fr.md#hausses-et-baisses-spot) livré. Scanner périodique et [indicateurs](README.fr.md#indicateurs-techniques-spot) livrés. [Zones de prix](README.fr.md#supports-et-résistances-spot) sur pivots confirmés |
| EXT-02 | Validé | Open interest et taux de financement via MCP | [Intérêt ouvert](README.fr.md#intérêt-ouvert-des-contrats) des perpétuels et futures à échéance, jusqu’à 100 points. [Financement](README.fr.md#taux-de-financement-des-perpétuels) des perpétuels, jusqu’à 400 règlements |
| EXT-03 | Validé | Exposition des 13 analyses via MCP | [Catalogue et plugins](README.fr.md#modules-locaux-via-mcp) pour 13 fonctions hors ligne. Approbation locale par plugin |
| EXT-04 | Validé | Historique local du compte au-delà de trois mois et courbe de capital | [Archive](README.fr.md#archive-locale-des-exécutions) par marché, recouvrement de 24 h et lacunes explicites. [Courbe en USD](README.fr.md#courbe-du-capital-trading) corrigée des flux déclarés |
| EXT-05 | Validé | Alertes de prix, notifications et tableau de bord Web | [Franchissements Spot](README.fr.md#alertes-de-prix-locales) en JSONL avec signal sonore local facultatif. [Rapport Web](README.fr.md#tableau-de-bord-web-local) sans serveur |
| EXT-06 | Validé | Serveur MCP distant et accès mobile | [Accès mobile](README.fr.md#accès-mobile-mcp-sur-réseau-privé) privé, TLS et jeton, quatre outils publics. Testé en mémoire uniquement |
| EXT-07 | En cours | Création de trailing stops et d’ordres à déclenchement, ordres groupés, levier, mode de marge et futures à échéance | [Levier isolé](README.fr.md#levier-isolé-des-perpétuels) des perpétuels linéaires livré. [Stops suiveurs](README.fr.md#stops-suiveurs), [déclencheurs](README.fr.md#ordres-à-déclenchement-indépendants) et [lots](README.fr.md#ordres-groupés) livrés. Modes de marge et ouverture de futures à échéance à arbitrer |
| EXT-08 | Validé | Contrôles préalables obligatoires et blocage selon les pertes sur les outils de trading existants | [Drawdown](README.fr.md#blocage-des-entrées-selon-le-drawdown) sur valeur brute, échec fermé pour les entrées et réductions conservées. [Plan obligatoire](README.fr.md#plan-obligatoire-avant-une-entrée) et journal des refus |
| EXT-09 | Validé | DCA, grille et automatisation de stratégies | [DCA](README.fr.md#dca-automatisé-en-simulation) simulé sur cotations horodatées, enveloppe de 50 USDT fictifs. [Grille](README.fr.md#grille-spot-en-simulation) de 100 USDT fictifs. [Stratégie](README.fr.md#stratégie-spot-et-journal-de-simulation) de 100 USDT fictifs avec journal. Simulation uniquement |

## Journal de validation

| Date | ID | État | Vérification et référence |
|---|---|---|---|
| 2026-12-18 | DOC-01 | Validé | Inventaire du code à partir de `64e4cef` et lecture des deux fichiers fournis dans `new-features-gpt/`. Documentation et suivi créés dans la copie de travail |
| 2026-12-18 | EXP-01 | Validé | Exécution locale du script avec ses trois relevés, tailles 100, 500 et 2 000, prix d’achat 101 contre vente 100 et probabilité 70 %. Résultats consignés dans le README. Aucun appel à OKX |
| 2026-12-18 | EXP-02 | Validé | Lecture d’un fichier JSON de test et rejet de trois cas sans données exploitables (liste vide, doublon, prix d’achat et de vente identiques). Liens locaux et commandes hors ligne du README vérifiés |
| 2026-12-18 | EXP-03 | Validé | Tests Go ciblés réussis sur la base `64e4cef` avec `TestToolsDependOnTradingMode`, `TestMissingCredentialsStillAllowsPublicData` et `TestAllowlistIsExactlyTheReviewedSet` |
| 2026-12-18 | DOC-02 | Validé | Ajout des deux listes de contrôle F01 à F24 et N01 à N14 avec descriptions et références aux tâches techniques. Aucune fonctionnalité cochée à ce stade |
| 2026-12-18 | SC-01 | Validé | 10 tests hors ligne ajoutés à la collecte de [pytest](https://github.com/atam84/okx-mcp/blob/c8b5d7e4ac2ed1dbd2142aadef7ffd8e93575186/pytest.ini). Suite complète hors réseau avec 1 722 tests réussis et 30 avertissements de dépréciation |
| 2026-12-18 | SC-02 à SC-04 | Validé | Parité avec les exemples Python, seuils inclusifs, données indisponibles et accès public dans les deux modes MCP. Compilation, `go vet ./...` et `go test -race -count=1 ./...` réussis |
| 2026-12-18 | N01 | Validé | Essai du binaire local via MCP sur les données publiques OKX à 23 h 21 UTC, sans identifiants. Trois paires évaluées pour 500 USDT, une admise et deux rejetées pour liquidité insuffisante au premier niveau. |
| 2026-12-18 | MD-01 · F01 · N03 | Validé | [Client public](internal/okx/candles_test.go) et [tests MCP](internal/mcpserver/candles_test.go) validés. Séries alignées sur une même heure, ordre UTC, clôture confirmée, doublons, trous, changement de jour, pagination et relecture sans réseau. N03 couvre l’alignement des données, MD-05 reste ouvert pour le régime de marché |
| 2026-12-18 | MD-01 · Essai public | Validé | À 23 h 27 UTC, BTC-USDT a fourni 5 bougies sur chaque période, identiques après relecture locale depuis un nouveau processus. Fenêtre étendue à 310 bougies de 1 min sans lacune. Aucun appel privé. Compilation, tests Go avec détection des accès concurrents et `go vet` réussis. 1 722 tests Python réussis, 30 avertissements. |
| 2026-12-18 | MD-02 · F02 · F21 | Validé | [Tests de flux](internal/orderbook/stream_test.go) et [tests MCP](internal/mcpserver/orderbook_test.go). Rupture de séquence, coupure, refus des incréments sans instantané, reconnexion, remplacement et suppression des niveaux, relecture hors ligne. Compilation, tests Go avec détection des accès concurrents, `go vet` et `go mod verify` réussis. 1 722 tests Python réussis, 30 avertissements |
| 2026-12-18 | MD-02 · Essais publics | Validé | BTC-USDT sans clé. MCP sur 20 niveaux après dix mises à jour, relecture identique et vérification des cinq meilleurs niveaux. Terminal en production et en démo, 11 états reproduits à l’identique dans chaque environnement. Écrasement d’un fichier existant refusé. |
| 2026-12-18 | MD-03 · N02 | Validé | [Tests de calcul](internal/orderbook/analysis_test.go) et [intégration MCP](internal/mcpserver/orderbook_test.go). Quantités de base et tailles USDT, bornes inclusives, dernier niveau partiel, carnet insuffisant, réinitialisation et secondes manquantes. Fenêtre synthétique complète de 1 800 secondes rejouée dans le terminal, 95ᵉ centile attendu et obtenu de 4 pb |
| 2026-12-18 | MD-03 · Essai public | Validé | Même capture BTC-USDT vérifiée via MCP, relecture locale, terminal et calcul indépendant avec Decimal. Quatre tailles simulées, dont un cas incomplet des deux côtés. Aucun ordre ni lecture du compte. Compilation, tests Go avec détection des accès concurrents, `go vet`, `go mod verify` et 1 722 tests Python réussis, 30 avertissements. |
| 2026-12-18 | SC-01 à SC-04 · MD-01 à MD-03 | Validé | Commit local `f5db340` sur `feature/okx-enhancements`. Six fonctionnalités validées et documentées |
| 2026-12-18 | MD-04 · N04 | Validé | [Tests MCP](internal/mcpserver/profitability_test.go) hors ligne dans les deux modes, frais asymétriques, pertes, équilibre et probabilités limites. Exemple vérifié sur le binaire avec +4,040909 USDT, +0,04040909 unité, seuil de rachat 99,8001 et espérance −4 pb. Concordance avec le prototype Python sur 100 scénarios supplémentaires |
| 2026-12-18 | MD-04 · Vérifications | Validé | Compilation, tests Go avec détection des accès concurrents, `go vet`, `go mod verify` et 1 722 tests Python hors réseau réussis. 30 avertissements de dépréciation dans `pandas_market_calendars` |
| 2026-12-18 | MD-04 · N04 | Validé | Commit local `dc09aed` sur `feature/okx-enhancements` |
| 2026-12-18 | MD-05 · N05 | Validé | [Tests MCP](internal/mcpserver/regime_test.go) sur séries fixes dans les deux modes. Hausse, baisse, neutralité, choc prioritaire, désaccord avec BTC, lacunes, volumes nuls, seuils et changement d’heure. F07 reste ouvert pour les autres indicateurs et périodes |
| 2026-12-18 | MD-05 · Rejeu | Validé | ETH-USDT et BTC-USDT à 23 h 00 UTC sur historique public. EMA 20/50, variation sur trois heures et VWAP vérifiés avec Decimal aux deux clôtures. Régime neutre et abstention reproduits hors ligne dans un nouveau processus. Compilation, tests Go avec détection des accès concurrents, `go vet`, `go mod verify` et 1 722 tests Python réussis, 30 avertissements de dépréciation |
| 2026-12-18 | MD-05 · N05 | Validé | Commit local `21a3e22` sur `feature/okx-enhancements` |
| 2026-12-19 | SIM-01 · N07 | Validé | [Tests comptables](internal/simulation/portfolio_test.go) et [MCP](internal/mcpserver/simulation_test.go) dans les deux modes. Quatre poches sur un même actif, réserves simultanées, double emploi refusé, pertes, apports et retraits identiques au témoin. Couverture du paquet `internal/simulation` de 99,1 % |
| 2026-12-19 | SIM-01 · Rejeu | Validé | [Exemple du README](README.fr.md#portefeuille-fictif-spot) vérifié sur le binaire. Réserve de 499,5 USDT puis 0,04 SOL isolé, soit +4 USDT face au témoin. Comparaison indépendante avec Decimal sur 100 scénarios, 2 000 cycles et 2 000 mouvements externes. Compilation, tests Go avec détection des accès concurrents, `go vet`, `go mod verify` et 1 722 tests Python hors réseau réussis, 30 avertissements de dépréciation |
| 2026-12-19 | SIM-01 · N07 | Validé | Commit local `b143d6b` sur `feature/okx-enhancements` |
| 2026-12-19 | SIM-02 · N06 | Validé | [Tests du courtier](internal/simulation/broker_test.go) et [du journal](internal/simulation/journal_test.go). Latence, expiration, annulation, priorité prix-temps, liquidité partagée, frais en devise reçue ou jeton tiers, arrondis et deux sens de cycle. Doublons, concurrence, journal incomplet et reprise après exécution partielle |
| 2026-12-19 | SIM-02 · Rejeu | Validé | [Lots d’exemple](examples/paper/) vérifiés sous Linux via MCP et plusieurs processus `paper`. Résultats identiques après renvoi des deux lots. 2 SOL vendus sur 5, rachat en deux exécutions, gain isolé de 0,00799 SOL et reliquat de 0,81 USDT. Tests Go avec détection des accès concurrents, `go vet`, `go mod verify` et 1 722 tests Python hors réseau réussis, 30 avertissements de dépréciation. Compilation croisée Windows amd64 et macOS arm64 |
| 2026-12-19 | SIM-02 · N06 | Validé | Commit local `5a7bbb3` sur `feature/okx-enhancements` |
| 2026-12-19 | SIM-03 · N08 | Validé | [Tests de risque](internal/simulation/risk_test.go) et [MCP](internal/mcpserver/simulation_test.go). Plafonds inclusifs, groupes corrélés, ordres partiels, jour UTC, baisse corrigée des flux, série de pertes, commission tierce, arrêt et rapprochement à 40 décimales. Les sorties restent actives. F16 et F17 restent ouverts pour le compte réel |
| 2026-12-19 | SIM-03 · Rejeu | Validé | [Scénario d’arrêt](examples/paper/risk.json) reproduit via le binaire Linux et MCP après chacun des dix événements, avec redémarrage et renvoi du lot. Rejeu sans contrôles des anciens exemples vérifié. Tests Go avec détection des accès concurrents, `go vet`, `go mod verify` et 1 722 tests Python hors réseau réussis, 30 avertissements de dépréciation. Compilation croisée Windows amd64 et macOS arm64 |
| 2026-12-19 | SIM-03 | Validé | Commit local `f744b0f` |
| 2026-12-19 | N09 | Validé | Tests Go du simulateur et exemple CLI validés. Objectif, invalidation, échéance, latence, reliquat et abstentions. |
| 2026-12-19 | N09 | Validé | Commit local `d08e2c2` |
| 2026-12-19 | N10 | Validé | Exemple CLI et tests Go validés. Autorisation de vente, socle intact, rachat bénéficiaire ou déficitaire sans apport et interruption de flux. |
| 2026-12-19 | N10 | Validé | Commit local `e6be0e7` |
| 2026-12-19 | N11 | Validé | Exemple de stress validé via CLI, tests MCP hors ligne et tests Go. Bougie future et événements désordonnés refusés, liquidité partielle, glissement, frais et latence vérifiés. |
| 2026-12-19 | N11 | Validé | Commit local `5bda8c1` |
| 2026-12-19 | N12 | Validé | Tests CLI, Go et MCP. Deux jours UTC, flux en crypto et USDT, réserves ouvertes, frais, budget DCA et absence de données futures. |
| 2026-12-19 | N12 | Validé | Commit local `0f92361` |
| 2026-12-19 | N13 | Validé | Tests de séparation temporelle, purge, calibration et invariance des prédictions aux résultats de test. Sur 128 journées fictives, écart test aux avoirs passifs de +5,555855 USDT pour les règles et +0,353874 USDT avec filtrage. |
| 2026-12-19 | N13 | Validé | Commit local `37dff83` |
| 2026-12-19 | N14 | Validé | Go avec détection des courses, go vet, compilation Linux, Windows et macOS, 1 722 tests Python hors réseau. Résultats CLI et MCP identiques sur six exemples. Chromium sur ordinateur et mobile, sans requête externe, trois alertes vérifiées. Tests d’échappement des notes et de protection des fichiers existants. |
| 2026-12-19 | N14 | Validé | Commit local `43e7fc3` |
| 2026-12-19 | N11 · Précision | Validé | [Test de régression](internal/simulation/replay_test.go) sur le dernier lot à 20 décimales. Même exécution après stress nul ou après réduction de moitié lorsque la liquidité reste suffisante. |
| 2026-12-19 | N11 · Précision | Validé | Commit local `efcf46f` |
| 2026-12-19 | F03 | Validé | [Client public](internal/okx/open_interest_test.go) et [outil MCP](internal/mcpserver/open_interest_test.go). Deux modes du serveur sans clé, contrôle des unités, historique incomplet, doublons et base nulle. Vérification publique sur BTC-USDT-SWAP avec deux mesures horaires et calcul indépendant de la variation. |
| 2026-12-19 | F03 | Validé | Commit local `897d3f8` |
| 2026-12-19 | F04 | Validé | [Client public](internal/okx/funding_rate_test.go) et [outil MCP](internal/mcpserver/funding_rate_test.go). Prévision distincte du taux réalisé, taux signé ou absent, intervalle variable, rejet des doublons et échéances périmées. Vérification publique sur BTC-USDT-SWAP avec trois règlements. |
| 2026-12-19 | EXT-02 · F03 et F04 | Validé | Vérification des paramètres par défaut via MCP sur ETH-USDT-SWAP et, pour F03, BTC-USD-261225. Tests Go avec détection des accès concurrents, `go vet`, `go mod verify`, compilations Linux, Windows amd64 et macOS arm64. Manifeste conforme aux 22 outils de lecture et aux 6 outils de trading optionnels. |
| 2026-12-19 | F04 | Validé | Commit local `95a26db` |
| 2026-12-19 | F05 | Validé | [Tests MCP](internal/mcpserver/movers_test.go) sur seuil inclusif, égalités, précision décimale, données anciennes et paires récentes. Vérification publique sur 500 paires, recalcul indépendant des dix variations affichées. |
| 2026-12-19 | F05 | Validé | Commit local `8cb9bd5` |
| 2026-12-19 | F06 | Validé | [Tests avec horloge simulée](internal/mcpserver/watch_test.go) sur 11 contrôles, interruptions, reprise, annulation et erreurs de sortie. Deux contrôles publics sur BTC-USDT et ETH-USDT sans répétition. Tests Go ciblés avec détection des accès concurrents et go vet. |
| 2026-12-19 | F06 | Validé | Commit local `84e4dfe` |
| 2026-12-19 | F07 | Validé | [Tests MCP et calculs](internal/mcpserver/indicators_test.go) sur séries constantes, haussières et baissières, fenêtres invalides, lacunes et rejeu local. Dix valeurs vérifiées indépendamment en Python décimal sur 120 bougies BTC-USDT de cinq minutes. |
| 2026-12-19 | F07 | Validé | Commit local `2e22294` |
| 2026-12-19 | F08 | Validé | [Tests des zones](internal/mcpserver/levels_test.go) sur plateaux, seuil de regroupement, confirmation différée et prix dans la zone. Rejeu MCP hors ligne identique, distances contrôlées sur six zones BTC-USDT. Suite Go avec détection des accès concurrents et go vet. |
| 2026-12-19 | F08 | Validé | Commit local `5e31249` |
| 2026-12-19 | F09 | Validé | [Tests du client](internal/okx/leverage_test.go) et [tests MCP](internal/mcpserver/leverage_test.go) sur doublures locales. Plafonds, permissions, environnement, modes net et long/short, confirmation, valeur modifiée, absence de répétition automatique et relecture. Aucun changement de compte envoyé à OKX. |
| 2026-12-19 | F09 · Validation | Validé | Suite Go avec détection des accès concurrents, go vet, go mod verify, compilation Linux, Windows amd64 et macOS arm64. Contrôle des 33 outils possibles dans le manifeste et des quatre combinaisons de permissions du serveur. |
| 2026-12-19 | F09 | Validé | Commit local `3271f65` |
| 2026-12-19 | F10 | Validé | [Tests du stop suiveur](internal/mcpserver/trailing_test.go) et [du client](internal/okx/algo_test.go). Ratio, distance, prix, plafond, permission, fermeture et absence de double envoi après erreur d’horloge. go vet réussi. |
| 2026-12-19 | F10 | Validé | Commit local `d1a31ab` |
| 2026-12-19 | F11 | Validé | [Tests du déclencheur](internal/mcpserver/trigger_test.go) en Spot et perpétuel. Contrôles des unités, du pas, du plafond au seuil, du type de prix et de la réduction. Tests de non-régression des ordres et go vet. |
| 2026-12-19 | F11 | Validé | Commit local `53d75fa` |
| 2026-12-19 | F12 | Validé | [Tests du lot](internal/mcpserver/batch_test.go) et [du client](internal/okx/batch_test.go) sur transport fictif. Signature, expiration, contrôles avant envoi, rejets partiels, identifiants absents ou dupliqués et incertitude réseau. Suite Go avec détection des accès concurrents et go vet. |
| 2026-12-19 | F12 | Validé | Commit local `0baba9d` |
| 2026-12-19 | F13 | Validé | DCA fictif sur cotations enregistrées ou publiques. Exemple hors ligne, intervalles, profondeur, lots, frais, doublons, budget et fraîcheur vérifiés avec `go test ./...` et `go vet ./...`. |
| 2026-12-19 | F13 | Validé | Commit local `a2e2ab2` |
| 2026-12-19 | F14 | Validé | Grille simulée, répartition par intervalle, priorité des sorties, profondeur, commissions, contrôles de prix et association des quatre exécutions de l’exemple vérifiés avec `go test ./...` et rejeu CLI. |
| 2026-12-19 | F14 | Validé | Commit local `6821804` |
| 2026-12-19 | F15 | Validé | Stratégie fictive, seuils et arrêt persistant, limite d’entrées, rejeu CLI et journal sans écrasement validés. `go test -race -count=1 ./...` et `go vet ./...` réussis. |
| 2026-12-19 | F15 | Validé | Commit local `c63bc05` |
| 2026-12-19 | F16 | Validé | Contrôle du sommet persistant par compte et environnement, seuil exact, rétablissement, données obsolètes, corruption, lot, déclenchement et réductions vérifiés sur doublures. `go test ./...` et `go vet ./...` réussis. |
| 2026-12-19 | F16 | Validé | Commit local `09d2a97` |
| 2026-12-19 | F17 | Validé | Plan, taille, cohérence du stop, coût, plafond agrégé et journal des refus vérifiés sur doublures. `go test ./...` et `go vet ./...` réussis, descriptions MCP et manifeste actualisés. |
| 2026-12-19 | F17 | Validé | Commit local `5e35692` |
| 2026-12-19 | F18 | Validé | Archive incrémentale par marché avec conservation sur 101 jours simulés, lacunes, déduplication, pagination, isolation des comptes et fichier inchangé après erreur. `go test ./...` et `go vet ./...` réussis. |
| 2026-12-19 | F18 | Validé | Commit local `51931ca` |
| 2026-12-19 | F19 | Validé | Série privée par compte, imports idempotents, flux aux bornes, correction exacte, exemple hors ligne et SVG valide sans écrasement. `go test ./...` et `go vet ./...` réussis. |
| 2026-12-19 | F19 | Validé | Commit local `4a953f8` |
| 2026-12-19 | F20 | Validé | Franchissements exacts à la hausse et à la baisse, absence de répétition, réarmement, redémarrage, fraîcheur, conflits, exemple CLI local. `go test ./...` et `go vet ./...` réussis. |
| 2026-12-19 | F20 | Validé | Commit local `79e968f` |
| 2026-12-19 | F22 | Validé | Rapport de compte hors ligne sur données fictives, HTML échappé, confidentialité et quatre vues vérifiés. `go test ./...`, `go vet ./...`, Chromium 390 et 1 380 px, aucune requête externe. |
| 2026-12-19 | F22 | Validé | Commit local `5667184` |
| 2026-12-19 | F23 | Validé | Transport mobile testé en mémoire par requêtes HTTPS simulées, initialisation, liste stricte, lecture factice, refus de compte et d’écriture, authentification et limites. `go test ./...`, `go vet ./...`, builds Windows amd64 et macOS arm64 réussis. Aucun déploiement. |
| 2026-12-19 | F23 | Validé | Commit local `6bd8408` |
| 2026-12-19 | F24 | Validé | Catalogue et appels locaux des 13 modules, entrées invalides, limites et démarrage sans Python vérifiés. Tests MCP en mémoire et par le binaire stdio. `go test -race -count=1 ./...`, `go vet ./...`, `go mod verify`, compilations Linux, Windows amd64 et macOS arm64 réussis. 1 722 tests Python hors réseau, 30 avertissements. Commit local `F24 Expose thirteen offline Python analyses through a bounded MCP bridge`. |
| 2026-12-19 | 1.0.0-beta | Validé | Aide par commande et sous-commande, variables d’environnement et version intégrée. README français, exemples JSON, liens et 38 outils vérifiés. Tests Go avec détection des accès concurrents, `go vet` et `go mod verify` réussis. [Compilation locale et empreintes](README.fr.md#compiler-la-distribution). |
| 2026-12-19 | 1.0.0-beta | Validé | [Emplacements de configuration](README.fr.md#emplacements-de-configuration) et binaire partagé entre Claude Code et Codex. `config paths` et `--config-paths` affichent les chemins en texte ou JSON sans consulter le trousseau. Priorité de `-config-dir`, `OKX_CONFIG_DIR` et des options propres aux poches vérifiée. Aide, tests Go avec détection des accès concurrents, `go vet` et `go mod verify` validés. |
| 2026-12-19 | DOC-02 · Plan de migration | Validé | Étapes G00 à G15 définies depuis `main` (`e7fbe7a`). Concordance des 13 noms avec le catalogue, la passerelle et les répertoires, liens locaux du plan et 38 cases F/N vérifiés. Aucun portage commencé. Commit local `Document the migration of thirteen MCP skills to Go`. |
| 2026-12-19 | G00 · Référence Python | Validé | [60 cas fictifs](internal/mcpserver/testdata/skills/) pour les 13 modules, dont 13 exemples, 27 autres résultats et 20 rejets. [Rejeu hors ligne](README.fr.md#rejouer-les-références-json-des-13-modules) intégral et ciblé G01, contrôle des horodatages et tolérances. Tests Go complets, détection des accès concurrents sur G00, `go vet`, `go mod verify` et 1 722 tests Python réussis, 30 avertissements. Commit local `G00 Record offline Python references for thirteen MCP skills`. |
| 2026-12-20 | ARCH-01 à ARCH-04 | Validé | Architecture approuvée, protocole et modèle de confiance documentés. 13 audits planifiés avant portage. Commit local `Define external plugin architecture and independent Python audits`. |
| 2026-12-20 | PLG-01 | Validé | [Tests du manifeste](internal/pluginmanager/manifest_test.go), cinq langages, syntaxe, versions bêta et bornes de compatibilité. Tests Go et `go vet ./...` réussis. Commit local `Validate plugin manifests and declared implementation languages`. |
| 2026-12-20 | PLG-02 | Validé | [Tests du scan](internal/pluginmanager/scan_test.go) avec répertoire absent, ajout, doublon, version incompatible, fichier altéré et liens symboliques. Tests Go et `go vet ./...` réussis. Commit local `Discover local plugin packages and verify compatibility without execution`. |
| 2026-12-20 | PLG-03a | Validé | [CLI](cmd/okx-mcp/plugins_test.go) et binaire Linux vérifiés avec deux paquets fictifs Go et Python. Colonne LANGUAGE, JSON, aide et chemins. Tests Go avec détection des accès concurrents, `go vet`, `go mod verify`, compilations Windows amd64 et macOS arm64 réussis. Commit local `List local plugins with language, version, compatibility and status`. |
| 2026-12-20 | PLG-03b | Validé | [Commandes locales](README.fr.md#approbation-et-exécution-locales) et [tests du gestionnaire](internal/pluginmanager/run_test.go). Exécutable Go fictif sous Linux, schémas, approbation et révocation, empreintes, lecture fichier et stdin, refus des doublons JSON, erreurs, verrou, délai et taille des échanges. Tests Go avec détection des accès concurrents, `go vet`, `go mod verify`, compilations Windows amd64 et macOS arm64 réussis. Plafond mémoire système sous Linux uniquement. Commit local `PLG-03b Validate, approve and run trusted local plugins`. |
| 2026-12-20 | PLG-04 | Validé | Six [outils MCP locaux](README.fr.md#plugins-via-mcp), cache et rafraîchissement, aide, révocation, changement de version et exclusion mobile. 44 outils possibles dans le manifeste. Tests Go et go vet réussis. Commit local `PLG-04 Expose approved local plugins and discovery over MCP`. |
| 2026-12-20 | PLG-05 | Validé | [SDK Go](sdk/go/) sans dépendance externe. Formats partagés avec le cœur, test de conformité réutilisable, erreurs et limites vérifiées. Tests Go du dépôt, SDK avec détection des accès concurrents et go vet réussis. Commit local `PLG-05 Share the Go plugin protocol and conformance tests`. |
| 2026-12-20 | PLG-06 | Validé | [Plugin count-samples](README.fr.md#tester-le-plugin-de-démonstration) compilé seul. Cycle CLI et MCP stdio en environnement temporaire, détection après démarrage, tableau imbriqué, refus avant activation et après révocation. Tests Go et go vet réussis. Commit local `PLG-06 Build and test an independent counting plugin`. |
| 2026-12-20 | PLG-07 | Validé | [Distribution](README.fr.md#distribuer-un-plugin-indépendamment) locale de count-samples 1.0.0, six ZIP vérifiés, empreintes et reproductibilité, refus de remplacement et de binaire altéré. Tests Go et go vet réussis. Commit local `PLG-07 Package and verify standalone plugin releases for six targets`. |
| 2026-12-20 | AUD-01 | Validé | [Audit du score](docs/AUDITS_PYTHON.md#aud-01--crypto-regime-analyzer). Arrondis exacts et rejet des booléens, 576 scénarios dans les deux ordres, 15 références MCP, 1 731 tests Python hors réseau, 30 avertissements, tests Go et go vet réussis. Commit local `AUD-01 Check regime scores against integer arithmetic and fix boundary rounding`. |
| 2026-12-20 | AUD-02 | Validé | [Audit des pertes](docs/AUDITS_PYTHON.md#aud-02--drawdown-circuit-breaker), limites inclusives exactes, UTC, cohérence temporelle et validation des thèses. 12 références MCP, 1 735 tests Python hors réseau, 30 avertissements, tests Go et go vet réussis. Commit local `AUD-02 Compare exact realized losses and validate offline circuit breaker records`. |
| 2026-12-20 | AUD-03 | Validé | [Audit de taille](docs/AUDITS_PYTHON.md#aud-03--position-sizer), comparaison au stop, minimum par lot, filtre des swaps. 187 tests Python du module, 11 références MCP, tests Go et go vet réussis. Commit local `AUD-03 Verify lot budgets and reject liquidation at the stop`. |
| 2026-12-20 | AUD-04 | Validé | [Audit de `pre-trade-discipline-gate`](docs/AUDITS_PYTHON.md#aud-04--pre-trade-discipline-gate). Date et symbole explicites, 48 scénarios de décision, 78 tests Python du module et 10 références MCP. Tests Go et go vet réussis. Commit local `AUD-04 Require explicit offline checklist dates and symbols`. |
| 2026-12-20 | AUD-05 | Validé | [Audit de `signal-postmortem`](docs/AUDITS_PYTHON.md#aud-05--signal-postmortem). Données complètes, rendements signés, 120 permutations, 82 tests Python du module et 10 références MCP. Tests Go et go vet réussis. Commit local `AUD-05 Validate complete five-day observations and aggregate decimal returns`. |
| 2026-12-20 | AUD-06 | Validé | [Audit de `technical-analyst`](docs/AUDITS_PYTHON.md#aud-06--technical-analyst). Semaines consécutives, bornes des pivots, 150 tests Python du module et 13 références MCP. Tests Go et go vet réussis. Commit local `AUD-06 Validate weekly history and bound pivot dates to the lookback`. |
| 2026-12-20 | AUD-07 | Validé | [Audit de `trade-performance-coach`](docs/AUDITS_PYTHON.md#aud-07--trade-performance-coach). Seuils décimaux et preuves structurées, 116 tests Python du module et 10 références MCP. Tests Go et go vet réussis. Commit local `AUD-07 Check decimal risk thresholds and reject ambiguous trade evidence`. |
| 2026-12-20 | AUD-08 | Validé | [Audit de `trader-memory-core`](docs/AUDITS_PYTHON.md#aud-08--trader-memory-core). Historique complet, vérification des dates et des contrats fractionnaires, 561 tests Python du module et 13 références MCP. Tests Go et go vet réussis. Commit local `AUD-08 Verify complete thesis lifecycles and timestamp formats`. |
| 2026-12-20 | AUD-09 | Validé | [Audit de `weekly-performance-digest`](docs/AUDITS_PYTHON.md#aud-09--weekly-performance-digest). Montants cumulés et devises, 54 tests Python du module, 10 références MCP, 1 782 tests Python hors réseau et 30 avertissements. Tests Go et go vet réussis. Commit local `AUD-09 Keep closure amounts separate from weekly return percentages`. |
| 2026-12-20 | AUD-10 | Validé | [Audit de `backtest-expert`](docs/AUDITS_PYTHON.md#aud-10--backtest-expert). Frais, alerte de perte et scores avant arrondi, 110 tests Python du module et 12 références MCP. Tests Go et go vet réussis. Commit local `AUD-10 Align crypto score boundaries and loss alerts with net expectancy`. |
| 2026-12-20 | AUD-11 | Validé | [Audit de `residual-edge-analyzer`](docs/AUDITS_PYTHON.md#aud-11--residual-edge-analyzer). Deux échelles, erreurs types et facteurs distincts, 52 tests Python du module et 13 références MCP. Tests Go et go vet réussis. Commit local `AUD-11 Scale variance checks and preserve unique regression factor identities`. |
| 2026-12-20 | AUD-12 | Validé | [Audit de `strategy-pivot-designer`](docs/AUDITS_PYTHON.md#aud-12--strategy-pivot-designer). Contrôle chronologique et facteur manquant, 99 tests Python du module et 11 références MCP. Tests Go et go vet réussis. Commit local `AUD-12 Review missing profit factors and validate iteration evidence`. |
| 2026-12-20 | AUD-13 | Validé | [Audit de `trade-hypothesis-ideator`](docs/AUDITS_PYTHON.md#aud-13--trade-hypothesis-ideator). Scores rationnels, ordre stable, 92 tests du module et 12 références MCP. Bilan des 13 audits, 152 références et 1 808 tests Python hors réseau réussis, 30 avertissements. Tests Go et go vet réussis. Commit local `AUD-13 Make card ranking deterministic and reject incomplete evidence`. |
| 2026-12-20 | G01 | Validé | [Plugin Go `crypto-regime-analyzer`](plugins/crypto-regime-analyzer/) 1.0.0. 15 références sans écart et 64 combinaisons de couverture, validation via le gestionnaire temporaire. Tests Go du cœur, tests du plugin avec détection de concurrence et go vet réussis. Commit local `G01 Port weighted crypto regime scoring as a standalone Go plugin`. |
| 2026-12-20 | G02 | Validé | [Plugin Go `drawdown-circuit-breaker`](plugins/drawdown-circuit-breaker/) 1.0.0. 18 références Python et Go sans écart dont six nouveaux cas pour la fin d’année, les pauses, les écritures partielles et les avertissements. Tests Go du cœur, tests du plugin avec détection de concurrence et go vet réussis. Commit local `G02 Port UTC drawdown and cooldown rules to an independent Go plugin`. |
| 2026-12-20 | G03 | Validé | [Plugin Go `position-sizer`](plugins/position-sizer/) 1.0.0. 11 références, 72 combinaisons de budgets et comparaison supplémentaire de 336 cas de perpétuels sans écart. Tests Go du cœur, tests du plugin avec détection de concurrence et go vet réussis. Commit local `G03 Port exact lot sizing and isolated liquidation estimates to Go`. |
| 2026-12-20 | G04 | Validé | [Plugin Go `pre-trade-discipline-gate`](plugins/pre-trade-discipline-gate/) 1.0.0. 10 références sans écart, 48 scénarios sans GO et dépassements décimaux. Tests Go du cœur, tests du plugin avec détection de concurrence et go vet réussis. Commit local `G04 Port offline pre-trade checklist and exact risk comparisons to Go`. |
| 2026-12-20 | G05 | Validé | [Plugin Go `signal-postmortem`](plugins/signal-postmortem/) 1.0.0. 10 références sans écart, 120 permutations, rendements absents refusés. Tests Go du cœur, tests du plugin avec détection de concurrence et go vet réussis. Commit local `G05 Port grouped five-day signal metrics and direction adjustment to Go`. |
| 2026-12-20 | G06 | Validé | [Plugin Go `technical-analyst`](plugins/technical-analyst/) 1.0.0. 13 références sans écart, limites des fenêtres, deux sens et 320 séries fictives comparées au calcul Python. Tests Go du cœur, tests du plugin avec détection de concurrence et go vet réussis. Commit local `G06 Port weekly reversals continuation checks and fractal pivots to Go`. |
| 2026-12-20 | G07 | Validé | [Plugin Go `trade-performance-coach`](plugins/trade-performance-coach/) 1.0.0. 12 références dont deux nouveaux cas, 25 couples de seuils et 256 comparaisons supplémentaires sans écart hors horloge. 160 références au total pour les 13 modules. Tests avec détection de concurrence et vérification des modules du cœur réussis. Tests Go du cœur, tests du plugin avec détection de concurrence et go vet réussis. Commit local `G07 Port offline trade process review and next-session rules to Go`. |
| 2026-12-20 | G08 | Validé | [Plugin Go `trader-memory-core`](plugins/trader-memory-core/) 1.0.0. 13 références sans écart. Le schéma embarqué conserve les règles du fichier audité et omet son identifiant relatif, sans résolution externe. Contrôle de chaque champ obligatoire. Tests Go du cœur, tests du plugin avec détection de concurrence et go vet réussis. Commit local `G08 Validate complete thesis histories in a standalone Go plugin`. |
| 2026-12-20 | G09 | Validé | [Plugin Go `weekly-performance-digest`](plugins/weekly-performance-digest/) 1.0.0. 10 références et 100 semaines synthétiques comparées sans écart. Agrégats par devise, durées UTC, multiples de risque et arrondis décimaux. Tests Go du cœur, tests du plugin avec détection de concurrence et go vet réussis. Commit local `G09 Port weekly performance metrics in an independent Go plugin`. |
| 2026-12-20 | G10 | Validé | [Plugin Go `backtest-expert`](plugins/backtest-expert/) 1.0.0. 12 références et 300 évaluations synthétiques sans écart. Seuils décimaux, frais par côté, financement au prorata, coûts inclus, priorité des décisions. Tests Go du cœur, tests du plugin avec détection de concurrence et go vet réussis. Commit local `G10 Port backtest grading and friction stress checks to Go`. |
| 2026-12-20 | G11 | Validé | [Plugin Go `residual-edge-analyzer`](plugins/residual-edge-analyzer/) 1.0.0. 13 références et 40 séries synthétiques à 1–10 facteurs dans la tolérance de G00. Contrôle analytique orthogonal et refus des séries mal alignées ou colinéaires. Tests Go du cœur, tests du plugin avec détection de concurrence et go vet réussis. Commit local `G11 Port residual diagnostics and Newey-West regression to Go`. |
| 2026-12-20 | G12 | Validé | [Plugin Go `strategy-pivot-designer`](plugins/strategy-pivot-designer/) 1.0.0. 11 références et 150 historiques d’évaluations Python de G10 sans écart hors horodatage. Tests des seuils stricts, de la chronologie et des priorités. Tests Go du cœur, tests du plugin avec détection de concurrence et go vet réussis. Commit local `G12 Detect stagnation from backtest histories in a Go plugin`. |
| 2026-12-20 | G13 | Validé | [Plugin Go `trade-hypothesis-ideator`](plugins/trade-hypothesis-ideator/) 1.0.0. 12 références sans écart, extraction seule et classement stable. Comparaison sur les 401 niveaux de preuve par centièmes entre 1 et 5. Tests Go du cœur, tests du plugin avec détection de concurrence et go vet réussis. Commit local `G13 Extract crypto context and rank supplied hypothesis cards in Go`. |
| 2026-12-20 | G14 | Validé | Les deux outils locaux utilisent le même catalogue et la même vérification des approbations. Le mode Python reste explicite via `-skills-dir`. Refus des identifiants externes, installation partielle, révocation, concurrence, annulation, seuils de taille et délai réel de 10 s testés. Tests Go et go vet réussis, serveur mobile inchangé. Commit local `G14 Route local skills through approved plugins with explicit Python compatibility`. |
| 2026-12-20 | G15 | Validé | [Test stdio](internal/mcpserver/skills_stdio_test.go) sur Linux amd64 avec cœur seul puis 13 exemples par les deux interfaces, sans Python à l’exécution. Les 160 références passent en Go et via la passerelle Python. Tests Go, détection de concurrence, go vet et go mod verify du cœur, du SDK et des plugins réussis. 1 808 tests Python hors ligne réussis, 30 avertissements de dépendance. Six binaires du cœur, quatre MCPB et 78 archives de plugins vérifiés en répertoire temporaire, avec licences et empreintes. Aide, manifeste et liens vérifiés. Comparaison du schéma de thèse déplacée dans les tests du dépôt pour rendre le paquet autonome. Commit local `G15 Verify standalone skill distribution and MCP stdio compatibility`. |
| 2026-12-20 | DOC-03 · Documentation bilingue | Validé | 18 paires de README avec navigation entre [anglais](README.md) et [français](README.fr.md). [Modes RO et RW](README.fr.md#modes-ro-et-rw), [architecture](README.fr.md#architecture-de-lapplication), [création de plugin](README.fr.md#créer-un-plugin-go) et [skill](README.fr.md#créer-un-skill). Tutoriel exécuté dans un dossier temporaire, liens locaux, exemples JSON et syntaxe Bash vérifiés. Manifeste identique dans les deux guides, tests Go avec détection de concurrence, go vet et go mod verify réussis. Les 84 ZIP des 14 plugins sur six cibles contiennent les deux langues. Commit local `DOC-03 Document access modes, architecture and extensions in English and French`. |
| 2026-12-20 | DOC-04 · Guides internationaux | Validé | Les 27 fichiers `SKILL.md` sont en anglais. Traduction des 13 guides de plugins et alignement de l’exemple dans les deux README. Vérification des champs, de la syntaxe Bash et des tests ciblés CLI, empaquetage et MCP stdio. Les 14 guides de plugins sont restitués à l’identique par `get_plugin_help` en configuration temporaire. Manifestes inchangés. Commit local `DOC-04 Write plugin skill guides and authoring examples in English`. |
| 2026-12-20 | MNT-01 · Nettoyage | Validé | Anciennes sauvegardes de compilation et caches locaux déplacés dans la corbeille. Exclusion des caches Ruff, du binaire pluginpack et des sorties de tests Go. Aucun fichier source retiré. Tests Go et go vet réussis depuis une extraction des fichiers suivis, sans environnement Python. Commit `MNT-01 Ignore local Go test artifacts and Ruff caches`. |
| 2026-12-20 | T01 · Exemples de backtest | Validé | Après la [fusion nº 2](https://github.com/atam84/okx-mcp/pull/2), reprise sur `feature/go-only-mit` depuis `c8b5d7e`. [Générateur Go](examples/backtest/main.go) comparé aux deux scripts avant retrait. JSON identique après décodage, 32 prédictions hors échantillon et 3 alertes du tableau de bord. Rejeu CLI hors ligne, tests et vet ciblés réussis. |
| 2026-12-20 | T02 · Simulation Spot | Validé | [Exemple Go](examples/scalping/main.go) avec les trois relevés historiques et les calculs du serveur. Sorties identiques au prototype sur huit cas avant retrait. [Tests hors ligne](examples/scalping/main_test.go) des filtres, frais, sources, doublons, horodatages et refus sans substitution. Validation et vet ciblés réussis. |
| 2026-12-20 | T03 · Retrait de Python | Validé | Après T01 (`8da56f2`) et T02 (`dd6c18f`), suppression de la passerelle, des derniers modules, de pytest et des dépendances. `serve` refuse `-skills-dir`. [Migration](README.fr.md#migrer-une-configuration-existante) vers les plugins approuvés. 27 guides anglais conservés, sources des audits accessibles à la révision `c8b5d7e`. Les 160 cas JSON et le catalogue sont inchangés. Tests Go, vet, vérification des modules et contrôle de l’aide réussis sur une extraction sans environnement Python. |
| 2026-12-20 | T04 · Licence MIT | Validé | Licence MIT d’Amine Tamdy pour le projet, le SDK et les 14 plugins. Mention de TraderMonty conservée dans les 13 portages. Vérification des licences des six compilations, des quatre extensions MCPB et des 84 ZIP temporaires. Tests avec détection de concurrence, `go vet` et `go mod verify` réussis pour les 16 modules Go. Documentation bilingue et liens locaux vérifiés. Commit local `T04 Ship the project MIT license and retain upstream notices in Go ports`. |
| 2026-12-20 | T05 · Mentions de tiers | Validé | Après T04 (`267d45b`), les 17 fichiers `LICENSE` sont identiques à celui du projet. Les anciennes licences de `skills/` et `strategies/` sont regroupées dans `THIRD_PARTY_NOTICES.md`. Vérification des 84 ZIP, avec la notice dans les 78 archives des 13 portages. Tests Go sur extraction propre, vet, contrôle des modules et des liens réussis. Commit local `T05 Separate upstream notices from the project MIT license`. |
| 2026-12-20 | CI01 | Validé localement | Go 1.27.5 après cinq alertes de bibliothèque standard. Correction de l’erreur masquée du rejeu `books` et retrait de deux champs inutilisés. Test de régression, lint, vet, vérification des modules, tests avec détection de concurrence et six compilations vérifiés dans une extraction temporaire. Commit `CI01 Check all Go modules and cross-build six targets`. |
| 2026-12-20 | CI02 | Validé localement | Gitleaks sur 91 commits après revue de sept occurrences dans les tests. Aucun appel vulnérable signalé par govulncheck sur les 16 modules avec Go 1.27.5. Trivy sans alerte critique. Compilation et seuil SARIF testés. Analyse complète CodeQL à confirmer sur GitHub. Commit `CI02 Scan Go modules, Git history and CodeQL alerts`. |
| 2026-12-20 | CI03 | Validé localement | Deux essais isolés, sans tag puis avec un tag local de test. 100 fichiers par lot, dont 84 ZIP de plugins et quatre extensions MCPB. Trivy a contrôlé 90 exécutables après mise à jour de x/mod en v0.40.0. Vérification des empreintes, rejet d’une archive altérée, installation et restauration dans un dossier temporaire Linux amd64. Tests Go et ShellCheck réussis. Commit `CI03 Package portable and native releases with SBOM and rollback checks`. |
| 2026-12-20 | CI04 | Validé localement | Badges dynamiques et guide bilingue. Contrôles CI et sécurité réutilisés avant publication. Actionlint, ShellCheck, 700 liens locaux, tests avec détection de concurrence des 16 modules et empreintes validés. Simulation hors ligne de la commande de publication pour un tag stable et une préversion. Attestations, badges et exécution GitHub à confirmer après envoi de la branche. Aucun tag distant ni déploiement. Commit `CI04 Gate tagged GitHub releases and document build status`. |
| 2026-12-20 | DOC-05 · Scripts | Validé | [Guide français](scripts/README.fr.md) et [guide anglais](scripts/README.md) avec les chemins attendus, la compilation locale, l’approbation temporaire et la distribution. Blocs Bash identiques et exécutés sur copie isolée. Détection des 14 plugins, validation des six ZIP de démonstration et contrôle des erreurs de chemin. Tests CLI, empaquetage et gestion des plugins réussis. Commit `DOC-05 Explain plugin builds and packaging in both scripts guides`. |
| 2026-12-20 | MNT-02 · Compilation groupée | Validé | [build-all-plugins.sh](scripts/build-all-plugins.sh) découvre les modules Go et prépare tous les paquets avant copie. [Guide bilingue](scripts/README.fr.md#compiler-tous-les-plugins). Test MCP stdio des 14 plugins désactivés par défaut. Compilations Linux amd64 et Windows ARM64, empreintes Windows, chemins avec espaces, refus d’écrasement et échec du dernier module vérifiés sur copies isolées. Tests Go du cœur, vet, lint et ShellCheck réussis. Commit `MNT-02 Build all Go plugins with one command`. |
| 2026-12-20 | MNT-03 · Installation des plugins | Validé | [install-all-plugins.sh](scripts/install-all-plugins.sh) et `plugins install [ID] -from DIR` avec simulation, contrôle des paquets, refus des conflits et des anciennes approbations applicables. [Guide bilingue](scripts/README.fr.md#installer-les-plugins-compilés). Installation isolée des 14 plugins désactivés, sélection d’un seul plugin, chemins personnalisés et test MCP stdio validés. Contrôles des 16 modules avec détection de concurrence et ShellCheck réussis. Binaire partagé inchangé. Commit `MNT-03 Install built plugins without granting approval`. |
| 2026-12-20 | MNT-04 · Déploiement local | Validé localement | [deploy.sh](scripts/deploy.sh) compile le cœur pour la machine, vérifie la version et l’aide des plugins puis réutilise l’installateur portable. [Guide bilingue](scripts/README.fr.md#déployer-okx-mcp-depuis-les-sources). [Test intégré à la CI](scripts/ci/test-deploy.sh) avec simulation, installation, seconde exécution identique, échec de compilation, refus des liens et restauration dans un répertoire temporaire Linux amd64. Tests Go du cœur, ShellCheck et actionlint réussis. Empreinte du binaire partagé inchangée. Commit `MNT-04 Deploy the local core from source with preview and rollback`. |
| 2026-12-20 | DOC-06 · Installation et diffusion | Vérifié localement | Installation depuis les sources en premier, distinction entre version du dépôt, fichiers temporaires de CI, GitHub Releases et GitHub Packages. La CI ignore les changements limités aux README de la racine et de scripts, au journal et au suivi. Workflow de sécurité indépendant. Aucun tag ni publication. Commit `DOC-06 Clarify source installs and skip CI for documentation-only changes`. |
| 2026-12-21 | CI05 · Reprise de publication | Validé localement | Création ou ajout des fichiers manquants, sans écrasement. Tests hors ligne et actionlint réussis. |
| 2026-12-21 | V01 | Validé localement | Version du cœur 1.0.1-beta et plugin Claude Code 1.0.0-beta. Tests CLI, plugins et serveur MCP réussis. |
| 2026-12-21 | C01 | Validé localement | Tests des priorités, des commandes, des options typées et du refus des secrets. Tests CLI et lint réussis. |
| 2026-12-21 | C02 | Validé localement | Exemple de démonstration, liste des types, validation et chemin effectif. Tests CLI et lint réussis. |
| 2026-12-21 | R01 | Validé localement | Liste contrôlée pour six plateformes, 16 noms uniques. ShellCheck réussi. |
| 2026-12-21 | R02 | Validé localement | Archive Linux avec plugin de démonstration, contrôle des empreintes, installation et retour arrière isolés. Les ZIP individuels restent disponibles via le script dédié. |
| 2026-12-21 | R03 | Validé localement | Manifeste global, modèle JSON et second niveau SHA-256. Vérification de l’archive extraite et détection d’une modification de documentation. |
| 2026-12-21 | R04 | Validé localement | Simulation sans écriture, sélection, refus d’identifiant inconnu et deux mises à jour dans un chemin temporaire avec espaces. |
| 2026-12-21 | R05 | Validé localement | Restauration et désinstallation simulées puis exécutées sous Linux dans un préfixe temporaire. Dossiers de récupération et fichier tiers conservés. |
| 2026-12-21 | R06 | Validé localement | Comparaison du contenu final avec les binaires soumis à Trivy et vérification de la liste de diffusion. Test d’altération Linux et ShellCheck réussis. |
| 2026-12-21 | R07 | Validé localement | 16 fichiers pour les 14 plugins actuels. Six archives vérifiées contre 90 exécutables contrôlés par Trivy. Essais d’installation et de restauration sous Linux. Exécution native macOS et Windows non réalisée. |
| 2026-12-21 | NEWS-N00 | Validé localement | Contrat du SDK et tests de visibilité à la date de décision. |
| 2026-12-21 | NEWS-N01 | Validé localement | SQLite sans CGO, transactions, tests de relecture historique et refus d’écriture en lecture seule. |
| 2026-12-21 | NEWS-N02 | Validé localement | Collecteur indépendant avec délais, limite 4 Mio, sources fixes, sans identifiants. Tests de rejet HTTP et lint réussis. |
| 2026-12-21 | NEWS-N03 | Validé localement | Deux pages publiques reçues, 40 annonces dans une base temporaire. Tests de chronologie et pagination. |
| 2026-12-21 | NEWS-N04 | Validé localement | Tests RSS et refus d’horodatage falsifié. 20 articles Fed et 25 incidents Solana reçus en environnement isolé. |
| 2026-12-21 | NEWS-N05 | Validé localement | Tests de regroupement, répétitions sur le même domaine et visibilité historique. |
| 2026-12-21 | NEWS-N06 | Validé localement | Tests ADA, SOL, symboles multiples et faux positifs par sous-chaîne. |
| 2026-12-21 | NEWS-N07 | Validé localement | Tests des négations, signaux contradictoires et rumeurs. Aucune confirmation implicite. |
| 2026-12-21 | NEWS-N08 | Validé localement | Plugin MIT 1.0.0-beta, SKILL en anglais, exemples, tests et exécution avec approbation temporaire. |
| 2026-12-21 | NEWS-N09 | Validé localement | Migration du schéma, synchronisation de 198 bougies ADA et BTC dans la base temporaire. Tests des bougies confirmées et des doublons. |
| 2026-12-21 | NEWS-N10 | Validé localement | Test des frais, de la clôture suivante, de l’absence de minute et du refus d’un horizon futur. Exemple CLI exécuté en isolation. |
| 2026-12-21 | NEWS-N11 | Validé localement | Tests des statistiques, de la chronologie et de l’indépendance temporelle des observations. |
| 2026-12-21 | NEWS-N12 | Validé localement | Tests hors ligne des quantités, coûts de sortie et scénario de conservation. Essai CLI isolé. |
| 2026-12-21 | NEWS-N13 | Validé localement | Tests sur le portefeuille fictif et le calendrier. Le filtrage ne transmet aucun montant. |
| 2026-12-21 | NEWS-N14 | Validé localement | Tests du rachat à quantité constante au seuil et de la rotation après frais. |
| 2026-12-21 | NEWS-N15 | Validé localement | Test du seuil de 1 minute et essai isolé d’une collecte de 20 annonces en JSON. |
| 2026-12-21 | NEWS-N16 | Validé localement | 11 outils MCP, contrôle des approbations et base absente. Lecture de 99 paires de clôtures ADA et BTC. Tests CLI, MCP et lint réussis. |
| 2026-12-21 | NEWS-N17 | Validé localement | 20 événements dans le rapport temporaire. Tests de neutralisation HTML et de refus d’écrasement. |
| 2026-12-21 | NEWS-N18 | Validé localement | Trois plugins approuvés seulement en environnement temporaire. Refus avant disponibilité, exécution partielle, rachat, frais, réserve et rejeu vérifiés. |
| 2026-12-21 | NEWS-N19 | Validé localement | 19 modules vérifiés avec détection de concurrence. Contrôles ciblés après durcissement SQLite, lint, vet, ShellCheck, actionlint et rejeu fictif réussis. Dernière distribution temporaire avec 16 fichiers, 6 plateformes et 108 exécutables analysés par Trivy. Restauration native testée sous Linux. Aucune publication. |
| 2026-12-21 | Installation répétée | Validé localement | Simulation sur les 17 plugins présents, lot mixte en répertoire temporaire, conservation des approbations et rejet des exécutables altérés. |
| 2026-12-21 | Configuration complète | Validé localement | Modèle unique embarqué par `config example`, section commune et 22 sections de commandes et actions, contrôle automatique des options. Validation, installation simulée, tableau de bord et simulations testés en espace temporaire. |
| 2026-12-21 | B01 | Validé localement | Test de régression sur trois articles importés au même instant : `limit 1` renvoie le plus récent, le calendrier l’échéance la plus proche. Le test échoue sans le correctif. Tests `internal/news` et `internal/mcpserver` réussis. |
| 2026-12-21 | B03 | Validé localement | Tests de la fenêtre de publication, de la page précédente et des bornes invalides. Outil MCP `get_asset_news` testé avec `published_since_ms`. Option ajoutée au modèle de configuration et contrôlée par les tests de `cmd/okx-mcp`. |
| 2026-12-21 | B02 | Validé localement | Tests SDK des paires, des noms collés, des sigles ambigus et des symboles demandés. Essai sur une copie des 145 titres publics de la base locale : FIL, PNUT, RVN, ZETA et CFX rattachés, aucun faux positif sur les devises fiat ni les actions tokenisées. Plugins d’actualités retestés. |
| 2026-12-21 | B06 | Validé localement | `plugin.Invalid` dans le SDK, relais par le cœur après contrôle du motif, emplacement et mot-clé des refus de schéma sans valeur. Tests SDK, `internal/pluginmanager` et références des 13 plugins. drawdown-circuit-breaker 1.0.1 nomme la ligne fautive (`theses[1].status_history[0].at`). |
| 2026-12-21 | B09 | Validé localement | Cas réel du 12 novembre rejoué dans trois ordres d’entrée : stop UNI et prise de profit XLM à la même seconde, puis une perte. Deux pertes consécutives et `COOLDOWN` dans tous les cas. Lint et référence du plugin réussis. Version 1.0.1. |
| 2026-12-21 | B05 | Validé localement | Règle du script Python d’origine rétablie : sans test de glissement, Execution Realism à 0, drapeau `no_slippage_test` et `VALIDATION_REQUIRED`. `years_tested` décimal avec les mêmes paliers de robustesse. Tests du plugin et références réussis. Version 1.0.1. Le minimum de 5 ans reste inchangé. |
| 2026-12-21 | B08 | Validé localement | Cas `market_regime_gate` critique reproduit : le test échoue avant correctif. La règle de maintien est réservée au verdict `OK`, une règle de revue la remplace sinon. Tests et références du plugin réussis. Version 1.0.1. |
| 2026-12-21 | B10 | Validé localement | Double comptage voulu (`fallthrough`, taux et précision en dépendent) : comptes inchangés, relation décrite dans le schéma de sortie et les deux README. Test du sous-ensemble et références réussis. Version 1.0.1. |
| 2026-12-21 | B07 | Validé localement | Fiches d’hypothèses : les 18 champs du schéma d’origine décrits et typés, règles textuelles ou objets acceptés comme avant, `priority_score` facultatif. trader-memory-core : format de `thesis_id` et transitions décrits dans le schéma, erreurs nommées (`thesis.status_history[0].status`). Tests, lint et références des deux plugins réussis. Versions 1.0.1. |
| 2026-12-21 | B04 | Validé localement | Logique du script d’origine rétablie avec des objets au lieu de fichiers : `GO` exige un régime `RISK_ON` ou `NEUTRAL` daté de moins de 24 h et un coupe-circuit `TRADING_ALLOWED` du même jour UTC. Douze cas dégradés testés (régime ancien, futur ou sans heure, `RISK_OFF`, rapports absents, `COOLDOWN`, coupe-circuit de la veille, risque manquant, stop absent, liste seule, intention inconnue). Références réussies. Version 1.1.0. Révise la conclusion d’AUD-04 ; un rachat sans stop reste `NO_GO` en attendant S02. |
| 2026-12-21 | S01 | Validé localement | Commande `risk show` (sommet, plancher, recul, suspension ; `-offline` sans OKX) et `risk rebase` avec aperçu puis `-confirm` en ligne de commande seulement, journal `risk/rebase.jsonl` en 0600 sans UID. Stockage du sommet extrait dans `internal/riskstate`, partagé avec la garde du serveur. Tests : verrou occupé, solde ancien, clé avec retrait, `confirm` refusé dans le fichier de configuration. Aucun accès OKX réel. |
| 2026-12-21 | S03 | Validé localement | `binary_model.illustrative` vaut `true` dès que la probabilité, le gain ou la perte reprend une valeur par défaut ; description de l’outil et README mis à jour. Sortie existante conservée, champ ajouté seulement. |
| 2026-12-21 | S04 | Validé localement | Test de non-régression sur les instructions envoyées à l’initialisation MCP : plafond configuré (110 et 250,5 USDT) repris, défaut de 1 000 USDT absent, aucun plafond en lecture seule. |
| 2026-12-21 | P1 bougies | Validé localement | `get_candles`, le cache local, `get_spot_indicators` et `get_spot_levels` acceptent `4h` (barre OKX `4H`) et `1d` (barre `1Dutc`, jour UTC de 00:00 à 00:00, pas la bougie OKX par défaut close à 16:00 UTC). Jusqu’à cinq périodes par appel, défaut inchangé. Test : fenêtres alignées, un appel par période, rejeu hors ligne identique, indicateurs sur 60 jours. |
| 2026-12-21 | P1 PL-11 | Validé localement (faux échange) | Outil en lecture `get_fee_rates` : un seul nouvel appel signé, `GET /api/v5/account/trade-fee`, ajouté à la liste blanche revue. Coûts en points de base (négatif = ristourne), groupe de frais de l’instrument via `groupId` des instruments, repli sur le taux de la devise de cotation ou de marge, aller-retour taker pour `cost_bps`, cache de 24 h. Format de réponse OKX lu dans la documentation (`feeGroup`) mais non vérifié sur un compte : à contrôler sur la clé démo. |
| 2026-12-21 | P1 QW-1 | Documenté | Section « Réel et démo en parallèle » dans les deux README et exemple `examples/clients/live-and-demo.json` : `-demo` explicite sur les deux serveurs, clé démo séparée, état déjà séparé (caches, sommets, trousseau) et état partagé (poches, journal des refus, approbations) avec `-config-dir` pour séparer. Correction du nombre de sections de configuration (23 avec `risk`). |
| 2026-12-21 | P1 QW-3 | Validé localement | OKX ne publie pas la date de dernier usage : chaque requête signée réussie est enregistrée (`keys/<empreinte>.json`, 0600, sans la clé, une écriture par minute au plus hors ordres, jamais de retour en arrière). `status` et `check_key_permissions` donnent l’usage précédent, l’expiration estimée à 14 jours et `key-expiry-soon` à 3 jours ; `status -offline` sans appel OKX sort en erreur sur alerte pour un contrôle planifié. Tests : seuils, clé avec IP, clé Read, démo séparée, crochet appelé seulement sur succès signé. |
| 2026-12-21 | P1 PL-06 | Validé localement | Plugin hors ligne `plan-builder` 1.0.0-beta porté de `okx-trading/plan.py` : `entry` (stop fourni, achat ou vente) et `exit_buy` (invalidation estimée à 15 % sous le prix), estimation identique à `planRisk` (prix limite du stop compris, valeur de contrat et cours USDT de la devise), réduction au plafond moins deux centimes au multiple du lot, `NO_PLAN` sinon. Références de `plan.py` retrouvées (1,0426 SOL, budget 4,99 ; rachat 3,07). Test serveur : les plans passent `planRisk` et un centime de moins est refusé. Compilé, validé, approuvé et exécuté par la CLI dans un dossier temporaire. |
| 2026-12-21 | P1 bougies | Validé localement | Décision okx-trading : garder `1d` sur le jour UTC et ajouter `1d_okx`, la bougie OKX `1D` close à 16:00 UTC, sur laquelle tournent leur régime BTC/SMA50, la stratégie G et les seuils de sécurité. Grille décalée de 16 h, dossier de cache distinct, `daily_close_utc` dans chaque série et fenêtre d’analyse. Tests : coupure juste avant et à 16:00, fuseau +09:00, 60 fichiers par période sans mélange. En P5, chaque règle de surveillance devra choisir sa clôture. |
| 2026-12-21 | S02 | Validé localement | `closes` remplace le plan pour un achat Spot (`place_order`, `place_trigger_order`). Le serveur lit la vente chez OKX (vente Spot exécutée, même paire, moins de 90 jours, frais en devise de cotation) et borne la valeur des achats qui la referment par son produit net. Registre local par compte (`risk/closes/`, verrou, écrit avant l’envoi) ; les achats précédents sont relus chez OKX : dépensé plus reste ouvert, annulé sans exécution à zéro, réservé deux minutes s’il est inconnu d’OKX, stop-achat réservé en entier. Achat au marché dimensionné en USDT obligatoire. Refusé en lot ; agrandir par `amend_order` exige un plan. Plafond par ordre et drawdown inchangés, refus avec le motif `closes`. Tests sur faux uniquement. |
| 2026-12-21 | B04 | Validé localement | Suite de S02, demandée par okx-trading : pre-trade-discipline-gate 1.2.0 accepte `closes`, l’identifiant OKX de la vente refermée, à la place de `stop_predefined`. Régime, coupe-circuit et risques toujours exigés ; identifiant mal formé `NO_GO`. `closes` n’apparaît en sortie que s’il est fourni : les références restent identiques. AUD-04 annoté (révision S02). |
| 2026-12-21 | DOC-AI | Validé localement | Nouveau fichier `AI_README-eng.md` destiné aux agents IA : règles à suivre, modes et options, emplacements, les 56 outils MCP avec leurs paramètres clés, contrôles d’ordres (plan, `closes`, drawdown, refus), cycle de vie et catalogue des 18 plugins avec entrées et décisions, recettes et CLI. Faits vérifiés sur le registre réel des outils (faux échange, sans réseau), les manifestes et l’aide CLI. Lien depuis les deux README ; compte anglais des outils hors trading corrigé de 45 à 46. |
| 2026-12-21 | B02 | Validé localement | news-impact-analyzer passe en 1.0.1-beta : son champ `assets` vient du rapprochement du SDK corrigé par B02, sa sortie change donc à la recompilation. Sans nouvelle version, deux paquets différents auraient porté le même numéro et l’installateur aurait gardé l’ancien. |
| 2026-12-21 | Installation locale | Installé | Cœur `c32dbf4` déployé dans `~/.local/bin/okx-mcp` (ancien : `okx-mcp.previous`, retour par `scripts/deploy.sh --rollback`). Paquets compilés dans `build/plugins-c32dbf4`. Remplacés et réapprouvés : backtest-expert 1.0.1, drawdown-circuit-breaker 1.0.1, pre-trade-discipline-gate 1.2.0, signal-postmortem 1.0.1, trade-hypothesis-ideator 1.0.1, trade-performance-coach 1.0.1, trader-memory-core 1.0.1, news-impact-analyzer 1.0.1-beta ; plan-builder 1.0.0-beta installé et approuvé. Les neuf autres gardent leur binaire et leur approbation. Anciens paquets et `plugins.json` sauvegardés dans `~/.local/share/okx-mcp/plugins-previous/2026-12-21/`. Tests réels confiés à la session okx-trading. |
| 2026-12-21 | P2 PL-15 magasin | Validé localement | Magasin SQLite par environnement (`live.db`, `demo.db`, `-data-dir` ou `OKX_DATA_DIR`, par défaut `~/.local/share/okx-mcp/data`), mode WAL, dossier 0700 et fichiers 0600, identifiant d’application et contrôle de l’environnement, schéma versionné avec copie `*.schema-N.bak` avant montée et refus d’un schéma plus récent. Bougies confirmées immuables : une valeur différente est refusée et notée (`candle_conflicts`). `get_candles` et les outils d’analyse lisent le magasin puis ne demandent que les créneaux manquants (`fetched_candles`). Ancien cache JSON importé une fois par série, en lecture seule, fichiers invalides listés. Tests : magasin absent, fichier étranger, démo renommée, montée de schéma, quatre écrivains concurrents, rétention, import, conflits, second appel sans requête. Aucun accès OKX réel. |
| 2026-12-21 | P2 PL-15 commandes `data` | Validé localement | `okx-mcp data stats`, `verify` (intégrité, trous, conflits ; code 1 en cas de problème ; fichiers ignorés de l’ancien cache listés sans échec), `import` (rejouable), `backfill` sans clé par tranches de 5 000 créneaux, `export` JSONL ou CSV sans écrasement (0600), `prune` avec `-retention`, `vacuum`. Section `data` du modèle de configuration. Tests sur doublure : import de 48 bougies sans perte avec un fichier endommagé, trou de trois heures détecté puis comblé par une seule requête de trois bougies, export filtré, rétention, refus des options invalides, magasin démo séparé. |
| 2026-12-21 | P2 PL-15 démon | Validé localement | `okx-mcp daemon [run|status]` sans clé ni ordre : à chaque passage, les 600 dernières périodes clôturées de chaque paire et période (seuls les créneaux manquants sont demandés), un instantané de ticker par paire en une requête, actualités publiques toutes les `-news-interval`, rétention horaire. Requêtes espacées de 220 ms. Un démon par magasin grâce à un bail dans la base, renouvelé à chaque passage et repris après expiration ; libéré à l’arrêt. État des collecteurs dans `daemon status` et `data stats`. `-once` pour un planificateur. Tests sur doublures : collecte complète puis second passage sans requête de bougies, erreur d’une paire sans bloquer les autres, second démon refusé puis relève, arrêt propre, espacement, client sans clé même avec une clé dans l’environnement. Essai réel sur les seules données publiques, dans un dossier temporaire et sans clé : 2 400 bougies BTC et SOL (1h, 1d_okx) et 2 tickers en 9 requêtes, second passage sans requête de bougies, `data verify` sans anomalie, dernière bougie 1d_okx close à 16:00 UTC, fichier en 0600. |
| 2026-12-21 | P3 PL-08 | Validé localement | Paramètre `tag` sur `place_order`, `place_batch_orders`, `place_trigger_order`, `place_trailing_stop`, `place_tp_sl` et `close_position` ; OKX reçoit lettres et chiffres limités à 16 (`T-ARB-4` → `TARB4`). Journal dans le magasin (schéma 2, copie `*.schema-1.bak` avant montée), par empreinte de compte : intention écrite avant l’envoi (étiquette, raison du plan, `closes`), puis réponse d’OKX, modifications et annulations. Journal indisponible : refus des ordres qui ouvrent ou augmentent une position (motif `journal`) ; stops, TP/SL, réductions, ventes au comptant, clôtures et annulations passent avec une note et une trace `risk/journal-errors.jsonl`. TP/SL attaché relié à son ordre par un identifiant client dérivé ; ordre issu d’un ordre conditionnel relié à son parent. Synchronisation en lecture seule : ordres ouverts, ordres terminés sur 3 mois (`orders-history-archive`, seul nouvel appel signé de PL-08), exécutions, registre `closes`. Outils `get_order_journal` et `get_strategy_pnl`, commande `okx-mcp journal show|sync|pnl|label` ; `label` n’écrit que dans le journal. Résultat T selon `tiers.py`, coût moyen ailleurs, P&L de clôture OKX pour les swaps. Contrôle hors ligne sur une copie temporaire des 29 exécutions T de `state.json` (supprimée ensuite) : +1,86871 USDT et 14 allers-retours, contre +1,86865 USDT et 14 dans `tiers.py` ; la vente UNI ouverte apparaît en attente de rachat. Tests sur doublures uniquement, aucun ordre ni appel OKX réel. |
| 2026-12-21 | P3 PL-09 | Validé localement | Outil `reconcile_orders` et commande `okx-mcp reconcile`. Ordres attendus : ordres ouverts du journal tel qu’enregistré, ou liste fournie (`expected`, `-file` en tableau JSON ou JSON par ligne, par exemple tirée de `state.json`), avec `order_id` ou `client_order_id`, l’instrument et, au choix, sens, prix, déclencheur, taille, quantité exécutée, état et étiquette ; seuls les champs fournis sont comparés. Rapport : manquants avec leur état final lu chez OKX (`filled`, `canceled`, `triggered` ou `not_pending` pour un algo, `not_found`), inattendus avec l’état et l’étiquette du journal, écarts, ordres créés par un ordre attendu (TP/SL attaché, ordre déclenché) à part, exécutions des 7 derniers jours absentes du journal. `in_sync` ; la CLI se termine en erreur au moindre écart. Aucun nouvel appel OKX, rien n’est modifié ; `-fix-journal` / `fix_journal` synchronise ensuite le journal local seulement. Tests sur doublures : ordre retiré volontairement de la liste signalé comme inattendu, ordre inconnu d’OKX `not_found`, ordre annulé sur OKX manquant avec `canceled`, exécuté avec `filled`, prix modifié et exécution partielle en écart, journal inchangé sans `fix_journal`, aucune écriture vers OKX. |
| 2026-12-21 | P3 PL-08 masquage | Validé localement | Oubli corrigé : `get_order_journal`, `get_strategy_pnl` et `reconcile_orders` ignoraient `serve -hide-amounts`. Ils retirent désormais quantités, valeurs, frais, plan et résultats (`amounts_hidden`), et gardent prix, états et étiquettes, comme `get_trade_history`. Un écart de taille ou d’exécution reste signalé, sans ses valeurs. Test sur doublure. |
| 2026-12-21 | P3 PL-10 | Validé localement | Outil `get_equity_report` et commande `okx-mcp value report|record|flows|import`. Valeur (Trading, Funding, Simple Earn Flexible, comme `get_portfolio`), argent mis (base de départ à ses prix + dépôts − retraits à leur valeur à l’arrivée), référence de `track.py` (base et dépôts gardés tels quels, un dépôt de coin reste ce coin), part marché, part trading, par jour ou par mois avec variations. Magasin en schéma 3 : instantanés, base de départ, flux. Collecte à la demande, au plus un instantané toutes les 5 minutes ; démon toujours sans clé. Deux GET signés ajoutés à la liste des appels : `asset/deposit-history` et `asset/withdrawal-history`. Seuls monnaie, montant, date et état sont décodés et conservés, sous une empreinte de l’identifiant OKX ; jamais d’adresse ni d’identifiant de transaction. Coin valorisé à la clôture de sa bougie d’une minute ; frais de retrait comptés. Les flux détectés ne comptent qu’après `value flows -accept`, en ligne de commande seulement (refusé depuis un fichier de configuration), après comparaison avec les flux déclarés (même monnaie, ±1 %, ±3 jours). `value import` lit `state.json` tel quel (autres clés ignorées). Contrôle hors ligne sur une copie temporaire de `state.json` (supprimée ensuite) : argent mis identique au montant déclaré, à l’arrondi près ; 375 instantanés sur 375 dans la tolérance de 0,1 % de `track.py`, écart maximal 0,000015 % (arrondis à 4 décimales du fichier). Tests sur doublures : base issue du premier instantané, dépôt non accepté puis accepté, dépôt en attente puis crédité, retrait avec frais, aucun identifiant OKX conservé, `-hide-amounts`, aucune écriture vers OKX. |
| 2026-12-21 | V02 | Validé localement | Cœur passé de 1.0.1-beta à 1.1.0-beta : P2 (magasin de données, commandes `data`, démon) et P3 (journal, `reconcile`, historique de valeur) ajoutent 4 outils, le schéma 3 et 3 lectures OKX, alors que la version installée (`c32dbf4`) affichait déjà 1.0.1-beta. Les 18 plugins Go et le plugin Claude Code (1.0.0-beta) n’ont pas changé depuis l’installation et gardent leur version ; le paquet MCPB suit le cœur. CHANGELOG : section 1.1.0-beta séparée. |
| 2026-12-21 | P4 PL-01 | Validé localement | Champ de manifeste `data_requests` : univers (`default_top`, `max` ≤ 100, `skip_assets`), bougies (`5m`, `1h`, `4h`, `1d`, `1d_okx`, ≤ 365 jours, ≤ 600 000 bougies), tickers, actualités (≤ 90 jours) et déblocages (≤ 180 jours). Champs d’entrée réservés `instruments`, `top`, `days`, `as_of`, `offline`. Le cœur collecte avant le lancement, hors du verrou des plugins et hors du délai du plugin. Il lit les bougies dans le magasin, ne demande à OKX que les bougies confirmées manquantes, attend la fin des pauses de débit et signale les conflits sans écraser. Il écrit `market.json` en lecture seule (≤ 64 Mio) dans le dossier temporaire privé, et le plugin reste sans clé ni réseau. L’empreinte du manifeste est revérifiée sous verrou. Délai jusqu’à 60 s pour ces seuls plugins, avec la limite CPU de `prlimit` alignée. Base d’actualités ouverte en lecture seule. SDK : `plugin.MainMarket`, `plugintest.RunMarket` ; un plugin ordinaire refuse des données non demandées. `okx.Instrument.InstCategory` (stocks pour les actions tokenisées, commodities pour l’or). CLI `plugins run/test` avec `-data-dir`, `-news-db`, `-demo` ; erreurs de collecte affichées (`market data: …`), erreurs du plugin toujours masquées. Exemple `count-candles` 1.0.0-beta. Acceptation : 50 × 1440 bougies 1h fournies depuis le magasin chaud et comptées en 0,4 s (exigé : < 5 s), sous `prlimit`. |
| 2026-12-21 | P4 PL-13 | Validé localement | Calendrier local des déblocages de tokens. Aucun flux téléchargé : pas de source publique gratuite aux conditions d’utilisation claires (DefiLlama non confirmé, Messari et Tokenomist payants), choix d’une source laissé à l’utilisateur. `okx-mcp news import-unlocks -file FILE [-source NAME]` importe un JSON ou un CSV d’une seule source (actif, date, quantité ou % de l’offre en circulation, catégorie). Un nouvel import d’une source remplace ses événements sur la période couverte. `okx-mcp news unlocks` et l’outil de lecture `get_token_unlocks` (51 outils hors trading) couvrent d’un jour avant le début à `days` après. `checked` ne vaut vrai que si une source importée couvre toute la fenêtre. Sources contradictoires marquées `conflict` avec `conflict_with` : écart de plus de 5 % à deux jours près, ou absence chez une source qui suit l’actif et couvre la date. Les deux versions sont gardées, rien n’est tranché. Base d’actualités en schéma 3 au premier import seulement (collecte en schéma 2 sinon), relue en lecture seule par le serveur et les plugins. Les plugins qui déclarent `unlocks` reçoivent les déblocages et `unlocks_checked`. Tests : analyse JSON/CSV et refus, remplacement par source, couverture, conflits de taille et d’absence, source qui ne suit pas l’actif, ouverture en lecture seule du schéma 3. |
| 2026-12-21 | P4 PL-02 | Validé localement | Plugin `range-scanner` 1.0.0-beta (core_min 1.1.0-beta, délai 60 s), alimenté par PL-01 : bougies 1h et 1d, tickers, actualités sur 30 jours, déblocages sur 30 jours ; univers par défaut des 40 paires les plus échangées, sans les stablecoins ni les actifs emballés de `grid_scan.py`. Par paire : amplitude, volatilité 30 j, variation, ratio d’efficacité, écart aux moyennes 7 et 50 j, allers-retours par jour et par pas ; grille partant d’USDT (portage exact de `grid_scan.py`) et paliers T partant des coins (vente à ref×(1+pas)^k, rachat de la même quantité un pas plus bas, ref qui suit la baisse tant que rien n’est vendu) ; liquidité à `size_usdt` comme `scan_spot_liquidity` ; score et `passed` avec motifs (catégorie exclue, pas en cotation, baisse, tendance, peu d’allers-retours, ticker absent, carnet invalide, volume, écart, profondeur, annonce de risque, déblocage ≥ 1 %, sources en conflit, taille inconnue). **Acceptation :** sur les 1439 bougies de `grid_scan.py` (l’API `/market/candles` n’en rend que 1440, dont celle en cours), les 51 instruments de `grid-scan-2026-12-21.json` sont reproduits à 1e-14 près en relatif (mesures et grilles) ; un test par motif de rejet ; 100 instruments × 6 pas × deux modes = 659 Ko au pire (< 1 Mio). Passage réel par le cœur (bougies publiques dans un répertoire temporaire, as_of 2026-12-21T17:00:08Z) : seuls STRK et HYPE passent mouvement, tendance et volume, comme dans la proposition. Leur carnet actuel (356 et 104 USDT au meilleur prix) ne les rejette pas à 50 USDT. Avec `size_usdt` 500 et un calendrier de déblocages de test, STRK est rejeté pour `insufficient_depth` et `token_unlock`, HYPE pour `insufficient_depth` et `token_unlock_conflict` (deux sources en désaccord). Outil `scan_spot_ranges` optionnel non ajouté : `run_plugin` suffit. |
| 2026-12-21 | DOC-AI | Validé localement | `AI_README-eng.md` vérifié contre le code après P4 : les 51 outils de lecture, 9 de trading et 1 de levier y figurent, et toutes les commandes de `okx-mcp help` aussi. Ajouts : l'option `-data-dir` du serveur, qui manquait ; la base d'actualités et son passage au schéma 3 ; `news_checked` et `unlocks_checked` ; les motifs de rejet et seuils par défaut de `range-scanner`, ainsi que son score ; `get_token_unlocks` dans la chaîne actualités ; la collecte de `plugins run` et `test` ; trois cas de dépannage (calendrier non importé, base refusée par un ancien binaire, erreur `market data: …`). |
| 2026-12-21 | DOC-AI | Validé localement | Deux corrections de la revue okx-trading. Journal indisponible : le mot « closes » désignait `close_position` mais pouvait se lire « les rachats `closes` passent ». Le message d’erreur (`internal/mcpserver/journal.go`), les README et `AI_README-eng.md` disent maintenant qu’en Spot tout achat attend le journal, rachat `closes` et stop d’achat compris, et que réductions, `place_tp_sl`, ventes Spot au comptant, `close_position` et annulations passent. Comportement inchangé. `value import` : la clé API enregistrée (Read suffit) est nécessaire pour identifier le compte, comme pour toute action `value` sauf `report -offline` ; ajouté au tableau des commandes, à la section Valeur et à `okx-mcp help value`. |
