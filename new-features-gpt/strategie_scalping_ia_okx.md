# OKX Spot · Gestion d’un portefeuille crypto par IA

**Cahier des charges fonctionnel et technique · 18 décembre 2026 · Simulation uniquement**

## 1. Mandat à confier au système

L’objectif consiste à tester si des allers-retours courts améliorent le résultat d’un portefeuille que l’on aurait autrement conservé. La référence part des mêmes soldes et reçoit les mêmes apports ou retraits au même moment. L’IA doit pouvoir conclure qu’aucune paire ne mérite une opération.

**Cadre marocain.** L’Office des Changes qualifie les transactions effectuées via les monnaies virtuelles d’infraction à la réglementation des changes. Les autorités financières ont également publié une mise en garde commune [1, 2]. Si cette réglementation s’applique à ta situation, limiter ce projet à l’étude de données publiques et au portefeuille fictif. Un projet de loi annoncé ne vaut pas autorisation. Vérifier le texte en vigueur et son application à ta situation auprès de l’Office des Changes et d’un conseil local qualifié avant tout usage réel.

**Hypothèses de travail.** OKX Spot sert de référence pour les données et les règles de marché. Le scénario utilise des USDT et des cryptos déjà détenues, sans emprunt, vente à découvert, levier ni produits dérivés. Les montants et seuils sont des hypothèses expérimentales, sans validation de rentabilité. Aucun accès au compte n’est nécessaire. L’USDT est un jeton dont le prix peut s’écarter du dollar [3]. Un solde en USDT ne constitue pas un solde bancaire en USD.

| Priorité | Décision | Mesure qui tranche |
|---|---|---|
| 1. Préserver le portefeuille | Refuser un ordre qui dépasse le risque ou touche aux réserves | Perte maximale simulée, exposition, liquidité |
| 2. Améliorer la performance globale | Comparer la valeur nette à la conservation passive | Écart en USD à un instant commun, frais inclus |
| 3. En hausse | Transformer un mouvement favorable en gain net de trésorerie | USDT nets réalisés sur le cycle terminé |
| 4. En baisse | Récupérer davantage d’unités d’un actif autorisé | Variation nette en unités du même actif, réserve de rachat incluse dans le bilan |

### Séparer trois poches et un compte témoin

- **Socle protégé.** Pour chaque actif, fixer une quantité minimale jamais mobilisable par l’algorithme. Le socle reste exposé au risque de marché. Le protéger des ventes du robot ne protège pas sa valeur.
- **Capital de travail.** Distinguer les USDT disponibles pour les achats et les unités disponibles pour les ventes. Une vente en attente de rachat immobilise son produit dans une enveloppe dédiée à cette paire.
- **Gains mis de côté.** À la clôture d’un cycle positif, transférer comptablement le gain hors du capital de travail en USDT ou en unités. Les pertes restent enregistrées et réduisent le budget. Aucun apport automatique pour les compenser.
- **Référence passive.** Copie virtuelle des quantités initiales. Aucune transaction tactique. Appliquer la même convention de valorisation au portefeuille géré et au témoin.

Exemple fictif de 10 000 USDT de valeur initiale, dont 6 000 de socle, 2 000 d’actifs mobilisables et 2 000 de trésorerie libre. Une vente de 500 d’actifs déplace environ 500 vers la réserve de rachat. Ce transfert ne crée aucun bénéfice.

## 2. La boucle de décision

| Fréquence indicative | Travail | Résultat enregistré |
|---|---|---|
| Au démarrage et après incident | Relire le journal, les soldes fictifs, les réservations et les ordres en cours | État cohérent ou blocage |
| À chaque événement | Mettre à jour prix, carnet, séquence, exécutions et risque | Données horodatées et alertes |
| Toutes les minutes | Recalculer liquidité, coûts, signaux et classement | Liste de candidats et motifs de rejet |
| À chaque clôture de 5 min | Confirmer le régime de chaque paire et du marché | Hausse, baisse, neutre ou choc |
| Avant chaque décision | Recalculer à la taille envisagée et vérifier le budget global | Intention bornée ou abstention |
| Après chaque exécution simulée | Imputer les frais, réserver ou libérer les soldes et ajuster la sortie | Position résiduelle exacte |
| En fin de journée UTC | Comparer avec la conservation passive, par actif et par régime | Rapport, écarts, éventuelle suspension |
| Chaque semaine | Revoir les erreurs, dérives, événements de marché et hypothèses de coût | Nouvelle expérience versionnée, sans promotion automatique |

La gestion d’un cycle ouvert est prioritaire sur la recherche de nouvelles occasions. Un changement de classement ne doit jamais faire disparaître la surveillance d’un engagement existant.

## 3. Choisir les cryptos en trois étapes

### A. Décider quels actifs peuvent finir en portefeuille

Tenir deux listes approuvées manuellement. La première autorise des allers-retours en USDT. La seconde autorise l’augmentation durable du nombre d’unités. La seconde est plus restrictive. Un actif liquide peut appartenir à la première tout en restant exclu de la seconde.

Pour chaque actif, renseigner sa fonction, les raisons de le conserver, l’exposition maximale, la quantité protégée, le scénario qui invaliderait la détention et la date de révision. Vérifier les sources du projet et les annonces de la plateforme.

| Question | Éléments à examiner | Réponse prudente si doute |
|---|---|---|
| Accepterais-je de le garder si je ne pouvais plus le vendre pendant un mois ? | Utilité, sécurité du réseau, incidents, gouvernance, dépendances | Interdire l’accumulation |
| L’offre risque-t-elle d’augmenter soudainement ? | Calendrier de déblocage, émission, concentration des détenteurs | Suspendre autour de l’événement défini |
| Puis-je réduire ma position sans déplacer le marché ? | Historique du carnet, nombre de places liquides, volumes et retraits suspendus | Réduire la taille ou exclure |
| Est-ce un risque déjà présent ? | Corrélation des rendements, même réseau, collatéral ou émetteur | Imposer une limite commune |
| Le marché fonctionne-t-il normalement ? | Radiation, maintenance, migration de jeton, incident, rupture de parité | Geler les nouvelles opérations |

Exclure du premier prototype les tokens à levier, les actifs sans historique suffisant et les paires dont l’unité ou le mécanisme est mal compris. N’ajouter aucune crypto simplement parce qu’elle a beaucoup baissé. Le prix nominal d’un jeton ne renseigne ni sur sa valorisation ni sur sa liquidité.

### B. Sélectionner les paires négociables à cet instant

Un point de base, noté pb, vaut 0,01 %. Tous les coûts ci-dessous sont exprimés dans cette unité. Exemple de paramètres pour un ordre fictif de 500 USDT, à rejouer sur plusieurs tailles.

| Filtre | Mesure | Première hypothèse à tester |
|---|---|---|
| Statut | Paire autorisée, marché au comptant ouvert, règles disponibles | Refus si une information manque |
| Volume | Somme échangée en devise de cotation sur 24 h | Au moins 50 M USDT, puis comparer à la médiane des 30 derniers jours |
| Écart achat-vente | 10 000 × (ask − bid) / milieu du carnet, avec milieu = (ask + bid) / 2 | Instantané ≤ 2 pb et 95e centile sur 30 min ≤ 4 pb |
| Premier niveau | Plus petit des montants au meilleur achat et à la meilleure vente | Au moins 5 fois l’ordre, soit 2 500 USDT pour le premier tri |
| Profondeur | Somme des prix × quantités sur chaque côté à 5 pb du milieu | Au moins 10 fois l’ordre de chaque côté |
| Glissement | Prix moyen pondéré d’exécution de la taille projetée contre meilleur prix du côté consommé | Au plus 2 pb par côté en situation normale |
| Activité et qualité | Deltas de carnet, horodatages, nombre de transactions | Refus si trou de séquence, flux périmé ou activité anormalement faible |
| Mouvement exploitable | Résultats historiques conditionnels au signal, dans le délai prévu | Exiger une espérance nette positive après stress et marge d’incertitude |
| Risque commun | Corrélation des rendements de 5 min sur 7 jours | Au-delà de 0,80, partager le budget de risque du groupe |

Le **bid** est le prix auquel on peut immédiatement vendre la quantité affichée. L’**ask** est le prix auquel on peut immédiatement acheter la quantité affichée. Les ordres peuvent disparaître. Échantillonner le carnet à intervalles fixes pour mesurer sa stabilité. Vérifier les deux sens, y compris le coût d’une sortie urgente. La volatilité indique une amplitude possible, sans donner le sens du mouvement.

### Exemple OKX Spot sur trois relevés indépendants

Le 18 décembre 2026, les réponses publiques OKX [10] ont fourni les mesures ci-dessous. Les horaires UTC diffèrent d’environ 31 minutes. Chaque ligne montre comment traiter un relevé isolé. Il serait incorrect d’en tirer un classement simultané. Les données obtenues pour XRP et DOT remontaient à plusieurs mois et aucun relevé exploitable de LINK n’était disponible. Ces trois paires sont donc absentes de ce tableau.

| Instrument | Heure UTC | Volume 24 h en M USDT | Écart en pb | Plus petit côté au meilleur prix en USDT | Préfiltre à 500 USDT |
|---|---|---:|---:|---:|---|
| BTC-USDT | 21 h 37 min 38 s | 500,42 | 0,0219 | 5 952,05 | À étudier |
| ETH-USDT | 21 h 06 min 48 s | 208,75 | 0,0669 | 914,47 | Premier niveau insuffisant |
| SOL-USDT | 21 h 37 min 39 s | 56,50 | 1,7414 | 6 003,23 | À étudier |

Pour ETH-USDT, la meilleure offre de vente était de 0,61136 ETH à 1 495,79 USDT, soit environ 914,47 USDT disponibles à ce prix. Notre règle de recherche exige une marge de cinq fois la taille, soit 2 500 USDT pour un ordre de 500. Le rejet vient de cette marge volontaire. Un ordre de 100 USDT aurait passé le même test. Aucun de ces exemples ne valide la qualité du carnet sur 30 minutes ou la rentabilité attendue.

Il faut recalibrer les seuils à partir de données OKX. Une méthode consiste à comparer, sur les périodes d’apprentissage uniquement, trois tailles fictives de 100, 500 et 2 000 USDT et trois seuils de volume de 10, 25 et 50 millions. Figer le choix avant d’ouvrir les périodes de test. Une paire rejetée à un instant reste surveillée si elle appartient à la liste autorisée.

### C. Classer les survivants en fonction du résultat net

Pour chaque couple paire-stratégie, constituer des observations comparables par régime, heure, taille et type d’ordre. Calculer le résultat du cycle complet par rapport à la conservation des mêmes fonds. En baisse, convertir l’écart d’unités au prix de fin du cycle pour comparer les candidats. Inclure les pertes, sorties à échéance, ordres partiels et tentatives sans exécution.

1. Estimer le résultat net moyen par tentative sur des périodes de validation successives. Ramener en pb du montant engagé. Ne pas multiplier de nouveau par la probabilité d’exécution si les non-exécutions sont déjà incluses.
2. Rééchantillonner des blocs de journées pour conserver la dépendance entre trades voisins. Prendre par exemple le 5e centile des moyennes comme borne prudente. Une série trop courte donne un résultat indéterminé.
3. Répéter en dégradant glissement, latence et exécutions. Utiliser la moins bonne des deux bornes. Refuser une borne négative, nulle ou inconnue.
4. Classer les candidats restants par cette borne décroissante pour un même horizon et budget de risque. À résultat proche, préférer la moindre perte extrême puis la meilleure liquidité. Éviter les positions redondantes. Une liste vide est valide.

## 4. Identifier le régime et déclencher un cycle

Le prototype distingue le contexte en 1 h, la confirmation en 5 min et le déclenchement en 1 min. Les durées qui suivent servent à construire un test reproductible. Calculer les indicateurs uniquement sur les bougies clôturées à l’instant de la décision. Simuler l’ordre sur le premier carnet disponible après le délai de calcul et de transport.

| Régime | Règle simple de départ | Comportement |
|---|---|---|
| Hausse | Moyenne exponentielle 20 périodes au-dessus de la 50 en 1 h, pente de la 20 positive sur 3 bougies et clôture 5 min au-dessus du VWAP horaire glissant | Chercher un repli suivi d’une reprise |
| Baisse | Moyenne 20 sous la 50 en 1 h, pente négative et clôture 5 min sous le VWAP horaire glissant | Chercher un rebond qui échoue sur un actif déjà détenu |
| Neutre | Signaux contradictoires ou trop peu d’historique | S’abstenir dans la première version |
| Choc | Incident ou écart, volatilité ou latence au-delà de la limite définie | Geler les engagements nouveaux et traiter ceux ouverts |

Le VWAP est le volume en devise de cotation divisé par la quantité échangée sur la fenêtre. Tester une confirmation sur deux clôtures successives de 5 min pour éviter les changements incessants. Utiliser BTC comme contexte supplémentaire pour les altcoins. Si le régime général contredit celui de la paire, tester l’abstention. Le mode choc est immédiat et prioritaire.

### Scénario H · accumuler des USDT en hausse

1. Exiger que la paire ait passé tous les filtres et que le budget libre couvre le cycle. Le socle existant reste intact.
2. Exemple de signal mesurable sur 1 min. Le plus bas précédent touche la moyenne exponentielle 20, puis la dernière bougie clôture au-dessus du plus haut précédent avec un volume supérieur à la médiane des 20 précédentes.
3. Fixer avant l’entrée le prix maximal d’achat, le niveau d’invalidation sous le creux du repli, l’objectif et l’échéance. Exemple de test avec 60 pb d’objectif brut, 40 pb d’invalidation et 5 minutes maximum. Refuser si le creux impose une perte supérieure au budget ou si un obstacle proche invalide l’objectif.
4. Simuler un achat limité. Annuler le reliquat à expiration, par exemple 3 secondes. Ne gérer à la revente que les unités effectivement créditées, nettes des frais.
5. Simuler la vente à l’objectif, à l’invalidation ou au délai maximal, selon le premier événement. Une sortie peut coûter plus que prévu. Inscrire les reliquats non vendables au bilan.
6. Mesurer les USDT nets et le coût d’opportunité par comparaison au témoin. Isoler le gain réalisé sans augmenter automatiquement la prochaine taille.

### Scénario B · accumuler des unités en baisse

1. Vérifier l’autorisation d’accumuler et l’inventaire mobilisable. Avec zéro unité disponible, il n’y a rien à vendre au comptant. Ne jamais emprunter pour contourner cette contrainte.
2. Exemple de rejet du rebond. Le plus haut précédent atteint la moyenne exponentielle 20 en 1 min, puis la dernière clôture repasse sous le plus bas précédent. Refuser une vente tardive après une chute sans rebond.
3. Déterminer la quantité à vendre, le seuil de rachat rentable, le prix d’invalidation en cas de remontée et la durée maximale. Réserver le produit de la vente uniquement pour ce rachat.
4. À la baisse visée, simuler le rachat avec le produit net. À l’invalidation ou au terme du délai, racheter avec cette même enveloppe si les données et le marché le permettent, même si cela restitue moins d’unités. Ne pas compléter avec de nouveaux fonds pour masquer la perte.
5. Si l’actif fait l’objet d’une suspension ou d’un incident fondamental, suspendre le rachat automatique et signaler la sous-exposition. Valoriser la trésorerie et les unités manquantes jusqu’à résolution.
6. Créditer seulement l’excédent réellement reçu. Si le prix rebondit, imputer le déficit d’unités. Ne pas repousser indéfiniment l’échéance dans l’espoir d’un meilleur cours.

**Test de référence.** Comparer aussi cette tactique à un achat programmé financé avec la même trésorerie initiale. Les unités achetées grâce à un apport extérieur ne constituent pas un gain du robot.

## 5. Faire les calculs avant de confier la décision à un modèle

### Comptabilité exacte d’un cycle simple

Dans les deux exemples, les frais de 0,10 % par opération sont fictifs et prélevés sur ce que l’on reçoit. Les prix sont les prix moyens effectivement simulés, déjà affectés par le carnet. On ignore ici les arrondis et la fiscalité. Si les commissions sont payées dans un troisième jeton, enregistrer aussi sa variation et sa valeur à chaque exécution [4].

- Poser F = (1 − frais d’achat) × (1 − frais de vente), avec les taux en décimal.
- **Achat puis vente.** Gain en USDT = capital initial × (prix de vente / prix d’achat × F − 1).
- **Vente puis rachat.** Gain en unités = quantité vendue × (prix de vente / prix de rachat × F − 1).
- **Rachat à l’équilibre.** Prix de vente × F. Pour gagner des unités, le rachat doit se faire sous ce seuil. Pour viser un gain relatif g sur les unités vendues, le plafond de rachat devient prix de vente × F / (1 + g).
- **Revente à l’équilibre.** Prix d’achat / F. Une hausse égale au total approximatif des deux commissions peut être insuffisante.

| Exemple fictif | Départ | Exécution | Résultat net |
|---|---|---|---|
| Hausse favorable | 500 USDT | Achat à 99 puis vente à 100 | 504,0409 USDT, gain de 4,0409 |
| Hausse invalidée | 500 USDT | Achat à 100 puis vente à 99 | 494,0105 USDT, perte de 5,9895 |
| Baisse favorable | 5 unités | Vente à 100 puis rachat à 99 | 5,040409 unités, gain de 0,040409 |
| Rebond défavorable | 5 unités | Vente à 100 puis rachat à 101 | 4,940599 unités, perte de 0,059401 |

Pour une vente à 100, le seuil est 99,8001. Un rachat à 99,90 perd donc des unités malgré la baisse. Si le portefeuille commence avec 20 unités à 100, en vend 5 puis les rachète à 99, il possède alors 20,040409 unités. Sa valeur est d’environ 1 984,00 USDT contre 2 000 au départ et 1 980 en conservation passive. Il gagne en unités, surpasse le témoin et perd de la valeur en même temps.

### Espérance de résultat avant l’ordre

Pour une approximation binaire en pb, prendre G comme gain brut, L comme perte brute positive, p comme probabilité de succès et C comme coût complet du cycle. L’espérance vaut p × G − (1 − p) × L − C. La probabilité d’équilibre vaut (L + C) / (G + L).

| Hypothèse | Valeur |
|---|---:|
| Gain brut si succès | 60 pb |
| Perte brute si échec | 40 pb |
| Commissions aller-retour | 20 pb |
| Écart et glissement cumulés | 4 pb |
| Probabilité d’équilibre | 64 % |
| Espérance à 60 % de succès | −4 pb, soit −0,20 USDT sur 500 |
| Espérance à 70 % de succès | +6 pb, soit +0,30 USDT sur 500 |
| Même probabilité, coût total de 32 pb | −2 pb, soit −0,10 USDT sur 500 |

Ce calcul binaire suppose deux résultats fixes et une exécution complète. En pratique, estimer séparément les scénarios objectif, invalidation, expiration, non-exécution et exécution partielle, puis additionner leurs résultats nets pondérés. Une probabilité produite par le modèle doit être calibrée sur des données indépendantes.

**Éviter le double comptage.** Pour une prédiction fondée sur le milieu du carnet, déduire les demi-écarts de chaque côté, le glissement et les commissions. Si le simulateur rejoue déjà des exécutions au bid et à l’ask en consommant la profondeur, seuls les coûts non intégrés restent à ajouter.

## 6. Fixer des limites indépendantes de l’IA

Les chiffres suivants servent à tester la réaction du logiciel. Ils ne définissent pas un niveau de risque adapté à une personne. Une limite déclenche une action et ne garantit jamais le prix d’exécution.

| Paramètre expérimental | Valeur fictive | Action |
|---|---:|---|
| Valeur initiale | 10 000 USDT | Recalculer à chaque événement significatif |
| Risque tactique par cycle | 0,05 % de la valeur, soit 5 USDT au départ | Inclure le coût de sortie sous stress |
| Taille maximale par cycle | 5 % de la valeur, soit 500 USDT au départ | Appliquer aussi les limites d’inventaire et de profondeur |
| Cycles simultanés | 2 au total, 1 par groupe corrélé | Interdire la réutilisation d’un solde réservé |
| Perte tactique quotidienne | 0,5 % de la valeur en début de journée | Suspendre les nouvelles entrées et examiner les cycles ouverts |
| Baisse globale depuis le sommet | 5 % de la valeur du portefeuille corrigée des flux | Alerter et suspendre les entrées, même si le robot bat le témoin |
| Trois échecs consécutifs sur une paire | Pause de 30 minutes | Vérifier le régime, les coûts et les flux avant reprise |
| Écart de rapprochement, ordre inconnu, flux interrompu | Tolérance nulle pour les entrées | Bloquer, réconcilier, documenter avant reprise |

Définir la perte tactique quotidienne comme la variation de l’écart de valeur entre portefeuille et témoin depuis le début du jour, positions ouvertes comprises. Suivre séparément les pertes absolues, y compris celles du socle. Une chute du socle peut franchir le seuil global sans aucune opération du robot.

**Taille maximale calculée.** Diviser le budget de risque par la variation défavorable majorée des coûts sous stress, exprimée en fraction. Prendre le minimum de ce résultat, du plafond de taille, du solde disponible, de la capacité du carnet et du budget résiduel du groupe. Arrondir vers le bas et refaire tous les contrôles. Si l’ordre devient trop petit, s’abstenir.

Exemple avec 5 USDT de budget, 0,40 % d’invalidation et 0,30 % de coûts stressés. Le calcul donne 714,29 USDT avant plafond, donc 500 USDT au maximum et 3,50 USDT de perte estimée au seuil. Pour une vente suivie d’un rachat, le risque est le coût de la sous-exposition par rapport à la conservation. Tester aussi une hausse brutale sans liquidité. Les gaps et les pannes peuvent dépasser le budget.

**Arrêt d’urgence.** Bloquer les nouvelles entrées, annuler les reliquats d’entrée identifiés, conserver les protections pertinentes, rapprocher les soldes et signaler les expositions. Ne jamais appliquer une vente générale aveugle. Interdire la martingale, le doublement après perte, le relèvement autonome des limites et les cycles sans échéance.

## 7. Construire l’IA et les données

### Architecture locale proposée

| Composant | Rôle | Choix possible |
|---|---|---|
| Collecteur public | Recevoir les flux et écrire les événements bruts immuables | Go, WebSocket et REST |
| Carnet et rejeu | Reconstruire les niveaux, simuler la file et la latence | Go ou Rust, calcul décimal ou entier en ticks |
| Recherche | Préparer les variables, entraîner, calibrer et comparer | Python, Polars, DuckDB, scikit-learn, puis PyTorch si utile |
| Stockage | Événements par paire et date, audit transactionnel | Parquet pour le marché, SQLite ou PostgreSQL pour les décisions |
| Gestionnaire de risque | Contrôler taille, soldes et réserves indépendamment du modèle | Processus Go séparé avec configuration versionnée |
| Courtier fictif | Simuler les exécutions sans fonction d’envoi réel | Moteur local isolé, données de marché en lecture seule |
| Supervision | Suivre coûts, incidents, performance et ruptures de données | Tableaux de bord et alertes, par exemple Grafana |

Une première version peut tenir dans deux programmes, un collecteur et simulateur en Go, puis un environnement de recherche en Python. Ajouter Rust ou les réseaux de neurones uniquement si les mesures justifient la complexité.

### Données minimales à enregistrer

- **Marché.** Horodatages de la plateforme et de réception locale, symbole, séquence, bid/ask, profondeur, prix, quantité, sens de l’agresseur, bougies clôturées, règles de marché et état de la paire.
- **Variables calculées.** Rendements sur 10 s, 1, 5, 15 et 60 min, volatilité réalisée, amplitude normalisée, distance au VWAP, pente des moyennes, volume relatif, écart, profondeur et déséquilibre du carnet. Comparer les rendements de la paire à ceux du BTC.
- **Décision.** Identifiant du cycle, versions des données, modèle et paramètres, régime, valeur des variables, probabilités, espérance, coût, taille demandée et autorisée, motif de refus, durée de validité.
- **Exécution.** Identifiants d’ordre et d’exécution, prix demandé, prix moyen obtenu, quantités exécutées et restantes, montant et devise des commissions, délais, réserve affectée, statut final.
- **Comptabilité.** Solde libre, réservé et protégé par actif, trésorerie, flux externes, valeur du témoin, taux USDT/USD horodaté et résultat par cycle.

### Ce que le modèle apprend

1. Créer d’abord une stratégie déterministe de référence. Enregistrer toutes les occasions admissibles, y compris celles que l’IA aurait rejetées.
2. Pour chaque instant candidat et chaque direction, rejouer l’ordre à la taille, aux prix et aux délais disponibles. Conserver la première barrière atteinte, le temps d’exécution, la fraction exécutée et le résultat net à l’échéance.
3. Entraîner une régression logistique puis des arbres de gradient pour estimer la probabilité d’exécution, la distribution des résultats et le risque défavorable. Comparer ensuite un réseau temporel si l’historique est suffisamment riche.
4. Calibrer les probabilités sur une période distincte. Parmi les signaux annoncés à 70 %, vérifier la fréquence observée et son intervalle d’incertitude. Comparer les prévisions avec un modèle naïf par régime.
5. Produire une intention structurée et courte. Le modèle peut choisir une direction et s’abstenir. Le gestionnaire de risque calcule la taille finale et peut toujours opposer un refus.
6. Utiliser éventuellement un modèle de langage pour synthétiser les rapports ou relever une annonce à vérifier. Aucune instruction provenant d’un site, d’un post ou d’une actualité ne peut débloquer un ordre ou modifier les permissions.

Exemple de sortie pour le scénario binaire défavorable, avec valeurs fictives.

```json
{
  "mode": "PAPER",
  "instId": "EXEMPLE-USDT",
  "instType": "SPOT",
  "tdMode": "cash",
  "regime": "UP",
  "candidate": "BUY_THEN_SELL",
  "decision": "HOLD",
  "horizon_seconds": 300,
  "win_probability": 0.6,
  "estimated_roundtrip_cost_bps": 24,
  "expected_net_bps": -4,
  "allowed_notional_usdt": 0,
  "reason": "NEGATIVE_NET_EXPECTATION"
}
```

## 8. Intégration OKX API v5 et sûreté opérationnelle

### Modes de fonctionnement à séparer

| Mode | Accès | Ce qui est effectivement réalisé |
|---|---|---|
| Simulation locale | Aucun compte, aucun secret | Script joint, données embarquées ou lecture d’un fichier JSON |
| Observation publique | Données publiques OKX, sans identifiants | Option de rafraîchissement du premier tri uniquement |
| OKX Demo Trading | Clé de démonstration dédiée, uniquement si disponible et autorisée | Spécification de tests d’intégration futurs, absents du script |
| Compte réel | Hors du périmètre | Aucun appel privé ni ordre |

### Contrat de données OKX

| Usage | Ressource ou canal | Règle de traitement |
|---|---|---|
| Instruments | `GET /api/v5/public/instruments?instType=SPOT` | Liste autorisée, `state=live`, `quoteCcy=USDT`, contrôle du mode de négociation, `tickSz`, `lotSz`, `minSz` et limites de taille |
| Premier tri | `GET /api/v5/market/tickers?instType=SPOT` | Utiliser `volCcy24h` pour le volume en USDT. `vol24h` est exprimé en unités de l’actif de base. Contrôler `ts` en millisecondes UTC |
| Prix et quantités | `bidPx`, `askPx`, `bidSz`, `askSz` | Multiplier les prix par les tailles pour obtenir les montants. Rejeter les valeurs vides, périmées ou croisées |
| Profondeur | WebSocket public `books` | Démarrer sur le message `snapshot`, intégrer les mises à jour et suivre `prevSeqId` et `seqId`. Un relevé ponctuel ne remplace pas un historique |
| Historique de bougies | `GET /api/v5/market/history-candles` | Contrôler l’unité de temps et ne retenir que les clôtures confirmées avec `confirm=1` |
| Frais, pour une intégration autorisée | `GET /api/v5/account/trade-fee?instType=SPOT&instId=BTC-USDT` | Associer le bon groupe tarifaire à l’instrument et vérifier les éventuelles promotions. Le script ne consulte aucun tarif privé |
| Suivi d’ordres de démo | Canal privé `orders` et lecture de `GET /api/v5/trade/orders-pending` | Reconstituer l’état initial et rapprocher les exécutions après une reconnexion |

### Points de contrôle spécifiques à OKX

1. **Unités.** Identifier la paire par `instId=BTC-USDT`, vérifier `instType=SPOT` et imposer `tdMode=cash` pour modéliser des opérations sans emprunt. Ne jamais substituer un contrat `-SWAP`. Pour un ordre limité, calculer la quantité de base puis arrondir au pas. Pour les ordres Spot au marché, préciser l’unité `tgtCcy`. Par défaut, `quote_ccy` à l’achat indique un montant en USDT et `base_ccy` à la vente indique une quantité de BTC. Confondre les deux change radicalement la taille.
2. **Frais.** Pour les taux Spot de l’API OKX, un signe négatif indique généralement une commission, un signe positif une remise. Utiliser les paramètres maker et taker du groupe `feeGroup` correspondant à l’instrument et contrôler la page tarifaire en cas de promotion [4]. Le simulateur demande des coûts positifs en pb et ne modélise pas les remises. Un taux de −0,0008 sur l’API correspondrait à 8 pb de coût, exemple fictif. Le coût dépend du rôle effectif de chaque exécution. Un achat maker et une vente taker peuvent avoir deux coûts différents.
3. **État initial.** Le canal `orders` ne fournit pas de photographie des ordres existants à l’abonnement. Mettre en mémoire les événements entrants, consulter les ordres ouverts et les exécutions récentes, puis rapprocher avant de reprendre. Conserver `clOrdId` pour la corrélation et `ordId` attribué par la plateforme. Dédupliquer les exécutions par instrument et `tradeId` lorsqu’il existe. Ne pas additionner plusieurs fois le cumul `accFillSz`. Enregistrer les commissions et leur devise effectivement constatées.
4. **Démo.** Pour un futur test autorisé, créer une clé exclusivement dans le mode de démonstration d’OKX. Ajouter l’en-tête REST `x-simulated-trading: 1`. Dans la documentation globale, les flux de démo utilisent `wss://wspap.okx.com/ws/v5/public` et `wss://wspap.okx.com/ws/v5/private`. Vérifier les domaines et la disponibilité selon l’entité du compte [8]. Bloquer tout démarrage si le profil sélectionné, les hôtes et les identifiants de démo ne concordent pas. Un résultat en démo ne valide pas les temps d’attente dans le carnet réel.
5. **Permissions.** Ne jamais transmettre de clé, secret ou passphrase au modèle. La permission OKX `Trade` peut inclure des transferts de fonds et des modifications de paramètres. Retirer uniquement la permission `Withdraw` ne suffit donc pas à isoler le risque [9]. Une application qui observe des données publiques n’a besoin d’aucune permission privée.

### Contrôles de simulation

- **Carnet.** Pour le canal incrémental, partir du snapshot WebSocket du même abonnement. Remplacer la quantité de chaque niveau modifié et supprimer les niveaux dont la quantité tombe à zéro. Sur perte de séquence, bloquer la paire et reconstruire le carnet [5].
- **Règles.** Charger les filtres de prix, de pas de quantité, de montant minimal ou maximal et les autres restrictions de la paire. Les vérifier aussi sur le second ordre après frais et arrondis [6].
- **Frais.** Les taux maker et taker varient selon les conditions. Un ordre limité peut consommer immédiatement la liquidité. Un ordre passif peut ne jamais être servi. Si les frais effectifs sont inconnus, tester un scénario défavorable et signaler l’incertitude [4].
- **Réalisme.** Pour un ordre agressif, consommer les niveaux du carnet après latence. Pour un ordre passif, modéliser le volume déjà en attente, ou utiliser une hypothèse conservatrice. Un prix touché ne garantit pas l’exécution. Si les deux seuils sont touchés dans une seule bougie sans ordre temporel connu, retenir le scénario défavorable et mesurer la sensibilité.
- **Exécutions partielles.** Sur 5 unités prévues dont 2 exécutées, gérer immédiatement les 2 reçues ou vendues. Annuler le solde périmé. Vérifier les événements tardifs avant de réutiliser le budget. Suivre les résidus sous le minimum négociable.
- **Reprise.** Persister l’intention avant l’envoi au courtier fictif. Dédupliquer les événements par identifiants. En cas de délai dépassé, un état inconnu impose une vérification du journal et du statut. Un nouvel envoi aveugle peut doubler la position [7, 8].
- **Séparation.** Le logiciel de simulation n’a besoin d’aucune clé. Pour les tests de démo, isoler les identifiants, limiter les adresses IP et les actifs autorisés, bloquer les appels de transfert au niveau de l’application et prévoir une révocation indépendante. Une clé de trading sans retrait peut encore provoquer des pertes [9].

## 9. Valider avant de déléguer

| Étape | Travail demandé | Critère de réussite |
|---|---|---|
| 1. Comptabilité | Rejouer cas gagnants, perdants, frais en jeton tiers, arrondis et exécutions partielles | Chaque variation de solde s’explique par un événement unique |
| 2. Référence | Comparer conservation passive, règles simples et IA sur le même capital | Chiffrer la contribution propre du modèle |
| 3. Test chronologique | Exemple avec 90 jours d’entraînement, 14 de calibration, 14 de test, puis décalage de 14 jours | Aucun résultat futur utilisé à l’entraînement, périodes et actifs représentatifs |
| 4. Cas défavorables | Doubler le glissement, augmenter les délais, enlever des exécutions, injecter une déconnexion et un choc de prix | Arrêts corrects, aucune duplication, budgets respectés ou dépassements signalés |
| 5. Test final intact | Réserver une période jamais utilisée pour choisir les règles ou les paires | Résultat net, incertitude et pertes extrêmes acceptables selon les limites fixées avant le test |
| 6. Simulation en temps réel | Journaliser les signaux et résultats sans mouvement de fonds, par exemple pendant 30 jours ou davantage | Plusieurs régimes couverts, écarts de simulation analysés et incidents résolus |
| 7. Revue humaine | Examiner séparément chaque stratégie, le cadre juridique et les permissions | Décision documentée de poursuivre la simulation, corriger ou abandonner |

Écarter des frontières d’entraînement les exemples dont la fenêtre de résultat déborde sur la période suivante. Ajuster les normalisations sur l’entraînement seul. Inclure les actifs disparus quand ils étaient disponibles pour éviter de ne tester que les survivants. Un historique de bougies permet une première étude de signaux, sans établir la qualité d’exécution d’un scalper.

### Rapport quotidien attendu

- Valeur initiale et finale en USDT et, avec taux indépendant, en USD. Écart au témoin corrigé des apports et retraits.
- Quantités avant et après, par crypto, avec unités immobilisées, perdues, gagnées et restant à racheter. Ne jamais additionner les quantités de cryptos différentes.
- Gains et pertes réalisés, variation latente, frais par devise, glissement, taux de rotation, coût moyen par cycle et pertes extrêmes.
- Nombre de candidats, refus par motif, cycles complets, partiels, expirés et restés ouverts. Pourcentage de réussite, gain moyen, perte moyenne et espérance nette par tentative.
- Plus forte baisse depuis un sommet, durée de récupération, exposition par groupe corrélé, résultat par régime et contribution de chaque paire.
- Latences médiane et au 95e centile, trous de données, écarts de rapprochement, versions du modèle et paramètres.

**Décision de recherche.** Si l’IA ne fait pas mieux que les règles simples hors échantillon, conserver les règles simples. Si aucune version ne fait mieux que la conservation passive dans les limites de risque choisies, conserver le portefeuille témoin. Une bonne simulation ne garantit aucun gain futur.

## 10. Reproduire les exemples

Le script Python 3.9+ utilise la bibliothèque standard. Il démarre hors ligne avec les trois relevés historiques. Changer les hypothèses avec les commandes suivantes. Les prix des deux scénarios comptables concernent un actif fictif et sont indépendants des prix du tableau.

```bash
python3 simulation_scalping_okx.py
python3 simulation_scalping_okx.py --taille 100
python3 simulation_scalping_okx.py --achat 101 --vente 100
python3 simulation_scalping_okx.py --frais-achat 8 --frais-vente 10 --proba 70
python3 simulation_scalping_okx.py --actualiser
python3 simulation_scalping_okx.py --actualiser --paires BTC-USDT,ETH-USDT,SOL-USDT
python3 simulation_scalping_okx.py --json tickers_okx.json
python3 simulation_scalping_okx.py --help
```

L’option `--actualiser` effectue une seule lecture publique sur le domaine global OKX. Par défaut, elle filtre BTC, ETH, SOL, XRP, LINK et DOT contre USDT. Elle ignore les relevés de plus de 15 secondes ou de plus de 2 secondes dans le futur et ne revient jamais silencieusement aux valeurs embarquées. Ces seuils sont destinés à l’illustration du tri, trop permissifs pour déclencher un scalp. L’accès dépend du réseau, du domaine et des conditions locales. Lors de la vérification, l’environnement d’exécution a reçu un refus HTTP 403 pour la requête groupée. Le traitement a été testé sur des réponses JSON publiques enregistrées. Le mode `--json` accepte la réponse complète d’un ticker ou de plusieurs tickers au format OKX, avec `code` et `data`, et la traite comme un historique.

Ce programme n’effectue aucune opération sur le compte. Il ne contient pas de modèle entraîné, de suivi continu du carnet, de contrôle d’éligibilité des instruments ou de test de rentabilité historique. Les seuils du premier tri restent à valider.

## Sources et traçabilité

Données issues des réponses publiques OKX Spot. Les heures propres à chaque instrument et les chiffres d’origine sont conservés dans le script. Les hypothèses de volume, de profondeur, de frais, de budget et de durée sont des paramètres d’expérience.

1. [Office des Changes · Mise au point sur les monnaies virtuelles](https://www.oc.gov.ma/fr/actualites/communique-mise-au-point-au-sujet-de-l-utilisation-des-monnaies-virtuelles)
2. [Office des Changes · Mise en garde commune des autorités financières](https://www.oc.gov.ma/fr/actualites/nouvelle-mise-en-garde-des-autorites-financieres-contre-lutilisation-des-monnaies)
3. [Banque des règlements internationaux · Stablecoin flows and spillovers to FX markets](https://www.bis.org/publications/working-paper-1340-stablecoin-flows-and-spillovers-fx-markets)
4. [OKX · Taux de commission du compte](https://www.okx.com/docs-v5/en/#trading-account-rest-api-get-fee-rates) et [grille tarifaire](https://www.okx.com/fees)
5. [OKX · Données de marché et carnet](https://www.okx.com/docs-v5/en/#order-book-trading-market-data-ws-order-book-channel)
6. [OKX · Instruments publics](https://www.okx.com/docs-v5/en/#public-data-rest-api-get-instruments)
7. [OKX · Canal de suivi des ordres](https://www.okx.com/docs-v5/en/#order-book-trading-trade-ws-order-channel)
8. [OKX · Environnement de démonstration](https://www.okx.com/docs-v5/en/#overview-demo-trading-services)
9. [OKX · API v5 et permissions](https://www.okx.com/docs-v5/en/)
10. Relevés publics de [BTC-USDT](https://www.okx.com/api/v5/market/ticker?instId=BTC-USDT), [ETH-USDT](https://www.okx.com/api/v5/market/ticker?instId=ETH-USDT) et [SOL-USDT](https://www.okx.com/api/v5/market/ticker?instId=SOL-USDT). Les liens donnent des valeurs évolutives.
