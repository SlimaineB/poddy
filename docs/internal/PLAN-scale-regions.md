# Scaling et HA des régions — notes de travail

État : les briques HA et multi-région décrites ici sont implémentées. Voir
`RUNBOOK-ha-multi-region-kind.md` pour le lab kind et
`website/src/content/docs/regions.md` pour la documentation publique. Les
sections « options » gardent l'historique des décisions.
Périmètre : (1) tunnels multi-région, (2) mise à l'échelle du control plane.
Le build multi-arch CI et la licence sont hors scope.

## 0. Modèle cible (validé)

- **Une seule base et un seul portail**, dans la région primaire.
- **Chaque région est indépendante** : son region manager possède l'API
  Kubernetes, les pods et les PVC, et ouvre un WSS sortant vers le primaire.
  SSH est terminé par le hub et tunnelisé vers la région.
- Le portail garde les utilisateurs, le RBAC, les templates et l'audit.
- La région peut appeler l'API interne du portail (accès, quotas). C'est le
  sens région → portail, pas le trafic utilisateur.

> **Mise à jour 2026-12-01** : ce point est résolu. Chaque replica hub publie
> dans un Lease Kubernetes l'adresse du pod qui possède le tunnel région. Une
> requête qui arrive sur un autre replica est forwardée en flux brut vers le
> propriétaire via `/api/internal/dial` (HMAC court). Aucun sticky routing,
> aucun gateway séparé n'est nécessaire. Le hub peut donc tourner à N replicas
> avec des régions. L'edge régional optionnel sort aussi le data-plane du hub.
>
> Le paragraphe ci-dessous garde le raisonnement d'origine.

Le **seul** point qui empêchait la HA du portail : pour le terminal, les IDE et
les ports, le portail doit joindre la région (portail → région). Un WSS sortant
atterrit sur un pod précis. Deux réponses simples, sans overlay dédié :

1. **Portail à 1 replica** : zéro code, on assume que le control plane n'est
   pas HA.
2. **Region gateway séparé** : un petit Deployment (1 pod, sans BDD) qui porte
   les WSS ; le portail HA lui forwarde le trafic région via un Service
   interne. Les régions ne changent pas.

Un réseau pair-à-pair répond à un autre besoin (P2P, latence, multi-cloud).
Ce n'est pas nécessaire pour ce modèle.

### Cible si aucun composant mono-replica n'est acceptable

Le portail et le region gateway tournent à N replicas. La seule chose à
partager est **qui possède quel tunnel** :

- Chaque region manager garde un WSS sortant vers le Service du gateway.
- À l'acceptation, le pod gateway enregistre la propriété de la région dans un
  Lease Kubernetes (`poddy-region-<region>`, `holderIdentity` = nom du pod) ou
  une table PG (`region_gateway_owners`) avec heartbeat.
- Une requête pour la région R peut arriver sur n'importe quel pod gateway :
  il lit le Lease. S'il est propriétaire, il sert localement ; sinon il
  forwarde vers le pod propriétaire (DNS headless/StatefulSet ou IP stockée
  dans le Lease).
- Mort du propriétaire : le Lease expire, la région se reconnecte à un autre
  pod et reprend la propriété. Les connexions en cours tombent, le client
  reconnecte (même comportement qu'un restart actuel).
- Résultat : portail HA + gateway HA, sans sticky et sans overlay dédié.

Variante encore plus simple : si l'inbound vers les régions est acceptable
(VPN/peering/private link), supprimer le gateway et appeler directement l'API
du region manager. C'est le moins de code et le plus HA ; le WSS n'existe que
pour éviter l'inbound.

### Variante « N portails, un par région » (transparente pour le user)

Principe : le trafic d'un workspace est servi par le portail de **sa** région.
Plus de tunnel inter-région, donc plus d'affinité. Le user garde une seule URL.

Deux façons de rendre ça transparent :

1. **Edge router stateless (recommandé)** : un hostname unique, N replicas,
   sans BDD. Il résout `workspace → région` (cache + table PG) et forwarde
   HTTP/WSS au portail régional en mTLS. Les pages globales (liste, users,
   quotas) vont au portail primaire. Auth terminée à l'edge ou au primaire :
   un seul cookie, pas de re-login.
2. **Hostnames régionaux + redirect** : `eu.`, `us.`, etc. Cookie sur
   `.example.com` et même clé de session. La liste globale lit le miroir PG et
   redirige vers la région du workspace. Plus simple, mais l'URL change.

Prérequis : l'edge doit pouvoir joindre chaque région (inbound, VPN, peering).
Si les régions sont sortantes-only, l'état des tunnels remonte à l'edge et il
faut le registre partagé + forwarding ; l'edge seul ne supprime pas le problème,
il le déplace.

Coût : la BDD centrale devient la dépendance globale. Chaque portail régional
qui écrit présence/quotas/accès paie la latence inter-région. Mitigation :
router seulement le **data plane** (terminal, ports, IDE, bastion) vers la
région ; garder le **control plane** (UI, RBAC, quotas, templates) au primaire,
avec un jeton court signé vérifié localement par le data plane.

SSH est le seul flux qui ne se route pas comme HTTP : soit hostnames bastion
régionaux visibles dans l'UI, soit un routeur SSH global qui lit
`workspace@` et forward en TCP. Détail des options : `DESIGN-ssh-bastion-tunnel.md`.

Le forwarding cross-cluster est **implémenté** sans bastion ni relais : le
portail hub sert SSH en processus et ouvre `tcp:<workspace>:22` dans le WSS
région ; l'agent région fait un port-forward local vers le pod. Les replicas
hub se relaient la session via les Leases Kubernetes et le port agent interne
(`/api/internal/dial`). Aucun LB régional, peering ou PrivateLink n'est
nécessaire pour SSH. Limites v1 : authentification par certificat SSH
uniquement, port 22, et le secret CA SSH doit être **partagé** entre hub et
régions.

Cible incrémentale : **un portail central HA + N data-planes régionaux + edge
router**. « N portails complets » marche aussi mais ajoute l'agrégation
globale et la latence BDD.

## 1. Regions : le problème

« Région » dans poddy = un cluster enregistré (nom + `hubUrl` + clé), pas
forcément une zone géographique. Plusieurs clusters dans la même région sont
donc plusieurs entrées `regions` : **même problème d'affinité**, puisque le
WSS est par cluster et atterrit sur un pod.

Ce qui change en same-region :

- La latence est faible. Si les clusters sont joignables (VPC/peering), la
  variante « appel direct, sans tunnel » est quasi gratuite : le portail appelle
  l'API du manager de chaque cluster. C'est le cas où il faut la préférer.
- Si les clusters sont isolés (pas de peering), même contrainte sortante-only
  → même gateway/registre.
- La BDD centrale n'est plus un problème de latence, mais l'agrégation globale
  reste si l'UI couvre plusieurs clusters.
- Aujourd'hui il n'existe pas de mode « direct » : tout cluster déclaré dans
  `regions` passe par le WSS. Le pivot reste la joignabilité réseau, pas la
  géographie.

Chaque region manager ouvre un WSS sortant vers le hub. La session vit dans le
process d'**un** pod hub (`internal/region/hub.go`, `internal/tunnel`). Les
autres replicas ne savent pas router vers cette région, d'où la consigne
historique « hub à 1 replica ou sticky routing ». Un ingress L7 classique ne
permet pas de cibler le pod qui possède le tunnel.

> **Résolu** : les replicas publient un Lease par région (`poddy-tun-region-*`)
> et forwardent vers le pod propriétaire via `/api/internal/dial`. La consigne
> « hub à 1 replica » n'est plus valable.

### Option A — court terme : assumer le hub mono-replica

- `fail` Helm si `replicaCount > 1` et `regions` non vide, avec override
  explicite (`regions.allowMultipleHubReplicas: true`).
- Documenter que la HA du hub et les tunnels région sont incompatibles
  aujourd'hui.
- Ajouter des métriques : tunnel connecté par région, dernier message,
  nombre de reconnexions, erreurs de routage. Alerte si un tunnel est absent.
- Effort : ~1 PR. Risque : aucun changement d'archi.

### Option B — cible recommandée : region gateway séparé

- Nouveau Deployment `poddy-region-gateway` (1 replica), exposé par l'ingress
  sur `/api/internal/region/tunnel` (WSS) et par un Service interne. Pas de
  BDD, pas d'état métier : uniquement les WSS vivants.
- Les region managers continuent de dialer `hubUrl` ; le portail (toutes
  replicas) forwarde les requêtes région vers le gateway via un Service
  interne.
- Portail stateless et HA ; un seul composant porte les tunnels. Restart du
  gateway = reconnexion WSS des régions, coupure de quelques secondes, pas de
  perte de données.
- HA du gateway si nécessaire : sharding par région (chaque région pointe vers
  un gateway donné) plutôt qu'un Service multi-replica, sinon on retombe sur
  le problème d'affinité.
- Effort : moyen. C'est un composant séparé, pas un overlay.

**Variante sans tunnel** : si chaque région est joignable en entrée depuis le
primaire (VPN, peering, private link), le portail appelle directement l'API du
region manager avec l'identité signée. Plus de WSS ni de gateway, portail HA.
Le tunnel actuel n'existe que pour éviter l'inbound vers les régions.

### Option C — non retenue : tunnels multi-hub / maillage complet

- Chaque region manager ouvrirait un WSS vers chaque pod hub.
- Suppose un accès L4/DNS vers tous les pods. Surdimensionné
  par rapport au modèle cible.
- À ne réévaluer que si le multi-région devient central (P2P, latence,
  multi-cloud).

### Recommandation

1. Option A tout de suite (garde-fou + métriques).
2. Option B comme cible si la HA du portail est nécessaire.

## 2. Scale : points chauds

Constats :

- `internal/server/workspaces.go:19` liste **tous** les workspaces à chaque
  requête, puis pagine en mémoire. `web/app.js:36` poll toutes les 5 s par
  onglet visible.
- `internal/server/access.go:347` throttle la présence 30 s **en mémoire par
  replica**.
- `internal/k8s/state.go:29` stocke le `corev1.PodSpec` complet de chaque
  workspace arrêté dans un seul ConfigMap `poddy-state` (limite 1 MiB).

### 2a. Read model via informers (le vrai fix)

- `SharedIndexInformers` sur les Pods et le ConfigMap `poddy-state`, index en
  mémoire par nom/owner/région/phase.
- `/api/workspaces` lit le cache ; recherche, tri et pagination serveur
  deviennent gratuits. Plus d'appels API par poll.
- Effort : moyen. C'est le prérequis pour des centaines de workspaces
  confortables.

### 2b. Polling moins coûteux

- Ajouter `ETag` / `If-None-Match` sur `/api/workspaces`, basé sur la
  resourceVersion de l'index ; répondre 304 quand rien n'a changé.
- Intervalle adaptatif : 5 s après une action, 30–60 s sinon. Le pause quand
  l'onglet est caché existe déjà.
- Option ultérieure : SSE (`/api/workspaces/events`) pour pousser les
  changements et supprimer le polling.
- Effort : faible.

### 2c. Présence partagée

- Déplacer le throttle dans PostgreSQL :
  `ON CONFLICT ... DO UPDATE ... WHERE access_presence.last_seen < now() - interval '25 seconds'`.
- Le cache mémoire devient une optimisation, pas une condition de correction.
- Garder le prune périodique (`maybePrune`).
- Effort : faible.

### 2d. Limite 1 MiB de `poddy-state`

- Option simple : sharder en N ConfigMaps (`poddy-state-<hash>` par nom ou
  owner), migration par lecture de tous les shards. Conserve le mode sans DB.
- Option radicale : PostgreSQL comme source des specs arrêtés, ConfigMap en
  bootstrap/cache. Plus invasif, casse la persistance sans DB.
- Effort : moyen.

## 3. Ordre conseillé

| Priorité | Chantier | Effort | Gain |
|----------|----------|--------|------|
| P0 | Garde-fou régions + métriques tunnel | faible | évite une config cassée |
| P0 | ETag/304 + intervalle adaptatif | faible | moins d'appels API |
| P0 | Throttle présence dans PG | faible | moins d'écritures, correct en HA |
| P1 | Informers pour la liste | moyen | scale horizontal réel |
| P2 | Sharding de `poddy-state` | moyen | dépasse la limite 1 MiB |
| P3 | Tunnel gateway dédié | moyen | non retenu : forwarding via Lease + edge régional |

## 4. Architecture retenue

Pas d’overlay pair-à-pair, pas de dépendance externe : le portail hub
est le control plane et le point d'entrée unique.

- Les agents des workspaces hub se connectent en sortant au portail (WSS).
- Les region managers ouvrent un WSS sortant vers le hub ; le hub route l'API,
  le terminal et SSH via `tcp:<workspace>:22` et un port-forward local.
- SSH est terminé dans le processus du portail hub (`:2222`), pas dans un
  bastion séparé.
- La HA ne dépend pas d'un tunnel « possédé » par un pod : chaque propriétaire
  publie un Lease Kubernetes (`workspace` ou `region`) et les autres replicas
  forwardent le flux brut vers lui via `/api/internal/dial` (HMAC).
- Le CA SSH est partagé entre le hub et les régions pour que les certificats
  émis par le hub soient acceptés dans `authorized_keys` des workspaces
  régionaux.

Cette conception respecte les contraintes : aucune exposition entrante par
région, aucun composant à opérer en plus, et pas de peering/VPN.

## 5. Décisions ouvertes

- [x] Option A, B ou C pour les régions ? Retenu : Leases + forwarding, puis
      edge régional pour le data-plane. Pas de gateway séparé ni d'overlay.
- [ ] Informers : Pods seulement, ou aussi `poddy-state` / volumes ?
- [ ] Sharding `poddy-state` : par owner (isolation) ou par hash (équilibrage) ?
- [ ] Faut-il un endpoint SSE ou l'ETag suffit-il ?
- [x] Le tunnel gateway doit-il être un composant du chart `poddy` ou un chart
      séparé ? Non : le forwarding inter-replicas et l'edge régional suffisent.

> **Validation multi-région sans peering (2026-11-24)** : testé avec deux
> clusters kind isolés (`poddy-hub` + `poddy-eu`), sans VPC peering ni transit
> gateway. Le region manager ouvre un WSS sortant vers le hub, le hub crée un
> workspace `region=eu`, et le SSH fonctionne via le tunnel région du portail.
> Le desktop suit l’`edgeUrl` régional quand il est annoncé.

> **Validation HA + edge (2026-12-01)** : lab kind mono-cluster avec hub
> `replicaCount: 3`, région `eu`, PostgreSQL de démo et edge régional.
> Validé : tunnel WSS région → hub, requêtes région servies par n'importe quel
> replica via Lease + `/api/internal/dial`, desktop SSH cross-replica, redirection
> `307` vers l'edge avec cookie `poddy_edge_*`, payload desktop avec
> `connectApi`/`connectTicket`, et reprise après suppression d'un pod hub.
> Procédure : `RUNBOOK-ha-multi-region-kind.md`.
