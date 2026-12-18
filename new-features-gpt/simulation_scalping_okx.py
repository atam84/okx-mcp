#!/usr/bin/env python3
"""OKX Spot. Simulation locale sans clé ni ordre. Réseau uniquement avec --actualiser. Python 3.9+."""
from argparse import ArgumentParser
from decimal import Decimal as D, InvalidOperation

from datetime import datetime, timezone
import time
import json
import re
import urllib.request

# Exemples indépendants provenant de GET /api/v5/market/ticker, en UTC.
RELEVES = [{"instType":"SPOT","instId":"BTC-USDT","last":"45611.8","lastSz":"0.004","askPx":"45609.7","askSz":"0.55722951","bidPx":"45609.6","bidSz":"0.1305","open24h":"45938.5","high24h":"46017.3","low24h":"43826.1","volCcy24h":"500419849.36437219","vol24h":"11131.35526967","ts":"1797629858966","sodUtc0":"44844.3","sodUtc8":"45371.5"},
           {"instType":"SPOT","instId":"ETH-USDT","last":"1495.65","lastSz":"1.670614","askPx":"1495.79","askSz":"0.61136","bidPx":"1495.78","bidSz":"9.704839","open24h":"1493.94","high24h":"1511.5","low24h":"1415.17","volCcy24h":"208748066.3209948","vol24h":"143145.129761","ts":"1797628008969","sodUtc0":"1437.73","sodUtc8":"1497.06"},
           {"instType":"SPOT","instId":"SOL-USDT","last":"57.42","lastSz":"2.798928","askPx":"57.43","askSz":"108.475146","bidPx":"57.42","bidSz":"104.549428","open24h":"57.91","high24h":"58.09","low24h":"54.66","volCcy24h":"56500839.81103865","vol24h":"1006595.810008","ts":"1797629859267","sodUtc0":"56.11","sodUtc8":"56.3"}]
PAIRES = "BTC-USDT,ETH-USDT,SOL-USDT,XRP-USDT,LINK-USDT,DOT-USDT"
URL = "https://openapi.okx.com/api/v5/market/tickers?instType=SPOT"


def donnees(args):
    if args.actualiser:
        req = urllib.request.Request(URL, headers={"Accept":"application/json"})
        with urllib.request.urlopen(req, timeout=10) as r:
            data = json.load(r)
    elif args.json:
        with open(args.json, encoding="utf8") as f:
            data = json.load(f)
    else:
        return RELEVES
    if not isinstance(data,dict) or data.get("code") != "0" or not isinstance(data.get("data"),list):
        raise ValueError("Réponse OKX invalide ou service indisponible")
    return data["data"]


def selection(rows, paires, now=None):
    index = {}
    for r in rows:
        if not isinstance(r, dict) or r.get("instType") != "SPOT" or r.get("instId") not in paires:
            continue
        key = r["instId"]
        if key in index:
            raise ValueError("Paire en double " + key)
        index[key] = r
    for key in paires:
        if key not in index:
            print(key, "• pas de relevé")
            continue
        r = index[key]
        try:
            ts = int(r["ts"])/1000
            if ts <= 0:
                raise ValueError
            if now is not None and not -2 <= now-ts <= 15:
                print(key, "• horodatage hors fenêtre, relevé ignoré")
                continue
            h = datetime.fromtimestamp(ts, timezone.utc).isoformat(timespec="milliseconds")
            values = [D(str(r[k])) for k in ("volCcy24h", "bidPx", "askPx", "bidSz", "askSz")]
            if not all(v.is_finite() for v in values) or values[0]<0 or min(values[1:])<=0 or values[1]>=values[2]:
                raise ValueError
            yield (key,h,*values)
        except (InvalidOperation,KeyError,TypeError,ValueError,OverflowError,OSError):
            print(key, "• relevé invalide ou carnet croisé")


B = D(10000)


def nombre(t):
    try:
        v = D(t.replace(",", "."))
    except InvalidOperation:
        raise ValueError("Valeur numérique attendue") from None
    if not v.is_finite():
        raise ValueError("Valeur non finie")
    return v


def tri(ligne, taille, volume_min, spread_max):
    symbole, heure, volume, bid, ask, qb, qa = ligne
    volume, bid, ask, qb, qa = map(D, (volume, bid, ask, qb, qa))
    if min(bid, ask, qb, qa) <= 0 or ask < bid:
        raise ValueError("Carnet invalide")
    spread = 2 * B * (ask - bid) / (ask + bid)
    niveau = min(bid * qb, ask * qa)
    motifs = []
    if volume < volume_min:
        motifs.append("volume")
    if spread > spread_max:
        motifs.append("spread")
    if niveau < taille * 5:
        motifs.append("niveau 1")
    return symbole, heure, volume, spread, niveau, motifs


def cycles(montant, achat, vente, fa, fv):
    # Prix effectivement simulés, frais prélevés sur l’actif reçu à chaque étape.
    facteur = (1 - fa/B) * (1 - fv/B)
    coeff = vente / achat * facteur
    return montant * (coeff-1), (montant/vente) * (coeff-1), vente * facteur


def esperance(gain, perte, cout, proba):
    return proba * gain - (1-proba) * perte - cout


def main():
    p = ArgumentParser(description=__doc__)
    src = p.add_mutually_exclusive_group()
    src.add_argument("--actualiser", action="store_true", help="lire les tickers publics OKX Spot une fois, sans clé")
    src.add_argument("--json", help="relire une réponse JSON OKX ticker ou tickers enregistrée")
    p.add_argument("--paires", help="liste séparée par des virgules, par exemple BTC-USDT,ETH-USDT")
    p.add_argument("--frais-achat", type=nombre, help="coût achat en pb, remplace --frais pour cet ordre")
    p.add_argument("--frais-vente", type=nombre, help="coût vente en pb, remplace --frais pour cet ordre")
    for nom, valeur, aide in [
        ("taille", "500", "notionnel en USDT"),
        ("volume-min", "50000000", "volume minimal, USDT sur 24 h"),
        ("spread-max", "2", "spread maximal en points de base"),
        ("frais", "10", "commission par ordre en points de base"),
        ("achat", "99", "prix d’achat effectif fictif en USDT"),
        ("vente", "100", "prix de vente effectif fictif en USDT"),
        ("autres-couts", "4", "spread et glissement du scénario probabiliste en pb"),
        ("proba", "60", "probabilité fictive de succès en pourcentage"),
        ("gain", "60", "gain brut en cas de succès, en pb"),
        ("perte", "40", "perte brute en cas d’échec, en pb")]:
        p.add_argument("--"+nom, type=nombre, default=valeur, help=aide)
    a = p.parse_args()
    if (min(a.taille,a.achat,a.vente,a.gain,a.perte) <= 0 or
        min(a.volume_min,a.spread_max,a.autres_couts,a.frais) < 0 or
        not 0 <= a.proba <= 100 or a.frais >= B):
        p.error("Paramètres hors limites. Consulter --help.")
    fa = a.frais if a.frais_achat is None else a.frais_achat
    fv = a.frais if a.frais_vente is None else a.frais_vente
    if min(fa,fv)<0 or max(fa,fv)>=B:
        p.error("Indiquer les frais comme coûts positifs en points de base.")
    if a.paires is None:
        a.paires = PAIRES if a.actualiser or a.json else ",".join(r["instId"] for r in RELEVES)
    paires = list(dict.fromkeys(k.strip().upper() for k in a.paires.split(",")))
    if not all(re.fullmatch(r"[A-Z0-9]{1,30}-USDT",k) for k in paires):
        p.error("Utiliser des paires Spot de type BTC-USDT.")
    try:
        rows = donnees(a)
        releves = list(selection(rows,paires,time.time() if a.actualiser else None))
    except (OSError, ValueError) as err:
        p.error(f"Lecture impossible • {err}")
    if not releves:
        p.error("Aucun relevé utilisable. Aucune substitution de données.")
    print("OKX Spot •", "lecture publique ponctuelle" if a.actualiser else "relevés historiques non synchronisés", "• aucun signal de trading")
    print("Paire     Volume 24 h (M USDT)  Écart (pb)   Niv. 1 min (USDT)   Résultat du préfiltre")
    for ligne in releves:
        s, h, v, e, top, motifs = tri(ligne, a.taille, a.volume_min, a.spread_max)
        raison = "rejet : " + ", ".join(motifs) if motifs else "à étudier"
        print(f"{s:<9} {v/10**6:>19.2f} {e:>11.4f} {top:>19.2f}   {raison}")
    for r in releves:
        print(r[0],r[1])
    print(f"Frais fictifs en pb • achat {fa} • vente {fv}")
    cash, unites, seuil = cycles(a.taille, a.achat, a.vente, fa, fv)
    print("\nDeux scénarios indépendants, actif fictif, prix exécutés, hors arrondis de marché")
    print(f"Achat puis vente • résultat net {cash:+.6f} USDT sur {a.taille} USDT")
    print(f"Vente puis rachat • variation {unites:+.8f} unité(s) sur {a.taille/a.vente:.8f} vendues")
    print(f"Prix de rachat pour retrouver les unités vendues {seuil:.8f} USDT")
    cout = fa+fv+a.autres_couts
    ev = esperance(a.gain, a.perte, cout, a.proba/100)
    seuil_p = 100*(a.perte+cout)/(a.gain+a.perte)
    print("\nModèle binaire indépendant, coûts additifs approximatifs et exécution complète")
    print(f"Coût {cout:.2f} pb • probabilité d’équilibre {seuil_p:.2f} % • espérance {ev:+.2f} pb")
    print(f"Espérance sur {a.taille} USDT = {a.taille*ev/B:+.4f} USDT par cycle")
    print("Espérance non positive : abstention." if ev <= 0 else
          "Espérance théorique positive : validation hors échantillon indispensable.")
    print("Aucun test historique de rentabilité. Aucune opération transmise.")


if __name__ == "__main__":
    main()
