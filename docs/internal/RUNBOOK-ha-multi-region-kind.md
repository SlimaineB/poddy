# Runbook — Full experience multi-région sur kind

> Dernière mise à jour : 2026-12-04
>
> Ce runbook couvre deux modes :
>
> - **Full experience multi-région** : trois clusters kind séparés (`hub`,
>   `eu`, `us`) avec Dex, PostgreSQL, MinIO, Gitea, templates et edges
>   régionaux. C'est le mode recommandé pour tester l'expérience complète.
> - **Variante manuelle HA mono-cluster** : l'ancien lab, conservé plus bas
>   pour les tests de replicas, Leases et forwarding.

## Raccourci full experience

Le déploiement complet tient en une commande :

```bash
make demo-multi-region
# ou
./deploy/demo/multi-region.sh
```

Le script est idempotent et réutilise les clusters `poddy-hub`, `poddy-eu` et
`poddy-us` s'ils existent. Il construit et charge `poddy:local`, crée les
Secrets, déploie Dex/PostgreSQL/MinIO/Gitea sur le hub, crée l'application
OAuth2 Gitea, installe metrics-server dans les trois clusters pour les métriques
live/FinOps, installe les templates et les releases Helm, puis vérifie
`/readyz` et les tunnels des deux régions.

Overrides utiles :

```bash
SKIP_BUILD=1 ./deploy/demo/multi-region.sh
DEMO_HOST=192.168.1.50 ./deploy/demo/multi-region.sh
CREATE_WORKSPACES=1 ./deploy/demo/multi-region.sh
RECREATE=1 ./deploy/demo/multi-region.sh
CLEANUP=1 DELETE_CLUSTERS=1 ./deploy/demo/multi-region.sh
METRICS_SERVER_VERSION=v0.9.1 ./deploy/demo/multi-region.sh
```

Détails et identifiants : `deploy/demo/README.md`.

## Modèle full experience

```text
browser ──► hub kind :30080 ──► poddy-system
                                  ├─ Dex :31556 (kind → 30556)
                                  ├─ Gitea :31300 (kind → 30300)
                                  ├─ MinIO :31900/:31901 (kind → 30900/30901)
                                  └─ PostgreSQL

region eu (kind) :30082 ──► poddy-eu ──► poddy-eu-workspaces
region us (kind) :30084 ──► poddy-us ──► poddy-us-workspaces
```

Le hub kind est créé avec des mappings de ports hôte pour le portail, SSH, Dex,
Gitea et MinIO. Les ports `31556`, `31300`, `31900`, `31901` et `31223` évitent
un conflit avec un cluster k3s existant qui possède déjà les NodePorts par
défaut ; les surcharger via `DEX_PORT`, `GITEA_PORT`, `MINIO_PORT`,
`MINIO_CONSOLE_PORT`, `SSH_PORT` si besoin. Les régions activent aussi les
backups S3 vers MinIO et autorisent l'egress workspace vers l'IP du hub dans
leur NetworkPolicy.

Dex est aussi configuré comme source OIDC de Gitea (source `dex`). La page de
login Gitea propose donc **Sign in with dex** ; le premier login crée le compte
Gitea à partir de l'email Dex, et le groupe Dex `admins` donne le rôle admin
Gitea. L'admin local `poddy` reste disponible comme fallback.

Le hub garde l'authentification OIDC, le RBAC, la liste des workspaces, les
tickets desktop/SSH et les credentials external-auth. Les régions gardent les
StatefulSets, PVC, l'agent broker, le proxy terminal/IDE/ports et leur tunnel
WSS sortant vers le hub. Les edges régionaux sont optionnels : sans `edgeUrl`,
tout passe par le tunnel hub → région.

## Variante manuelle HA mono-cluster

Les sections suivantes décrivent l'ancien lab sur un seul cluster kind, avec un
hub HA (`replicaCount: 3`) et une région `eu`. Elles restent utiles pour tester
le routage cross-replica et la perte d'un pod, mais ne représentent pas le
déploiement full experience ci-dessus.

### Modèle mono-cluster

```text
browser ──► hub Service :30080 ──► un portal replica
                                      │ Lease + /api/internal/dial
                                      ▼
                              replica propriétaire du tunnel eu
                                      │ WSS sortant
                                      ▼
                              region manager eu (namespace poddy-eu)
                                      │ Kubernetes API
                                      ▼
                              workspaces poddy-eu-workspaces

browser ──► edge eu :30082 ──► region manager eu ──► workspace
            (ticket signé court, pas de relais hub)
```

Limite : kind sur un seul nœud ne teste pas la perte d'un nœud, ni la HA
PostgreSQL. Il teste les replicas applicatifs, le routage inter-pods, les
Leases et les Secrets partagés. Pour la perte de nœud, utiliser un kind
multi-nœuds ou un vrai cluster.

## Prérequis

- Docker, kind, kubectl, helm, go, jq, curl, openssl, ssh-keygen.
- Variables communes :

```bash
export KUBECONFIG=/tmp/poddy-ha-kind.kubeconfig
export CLUSTER=poddy-ha-lab
export HUB=http://127.0.0.1:30080
export EDGE=http://127.0.0.1:30082
```

## 1. Cluster kind

```bash
kind create cluster \
  --name "$CLUSTER" \
  --kubeconfig "$KUBECONFIG" \
  --wait 300s
```

Vérifier la classe de stockage par défaut (`kubectl get storageclass`). Les PVC
PostgreSQL et workspaces en dépendent. Si le cluster n'a pas de classe par
défaut, installer local-path-provisioner avant de continuer.

## 2. Images et namespaces

```bash
docker build -t poddy:lab .
docker pull ghcr.io/slimaineb/poddy-workspace-base:latest
docker pull docker.io/library/postgres:16-alpine
kind load docker-image --name "$CLUSTER" \
  poddy:lab \
  ghcr.io/slimaineb/poddy-workspace-base:latest \
  docker.io/library/postgres:16-alpine

kubectl create namespace poddy-system --dry-run=client -o yaml | kubectl apply -f -
kubectl create namespace poddy-workspaces --dry-run=client -o yaml | kubectl apply -f -
kubectl create namespace poddy-eu --dry-run=client -o yaml | kubectl apply -f -
kubectl create namespace poddy-eu-workspaces --dry-run=client -o yaml | kubectl apply -f -
```

Le namespace `poddy-workspaces` est requis par le chart du hub même s'il
n'héberge aucun workspace local. La région utilise `poddy-eu-workspaces`.

## 3. Secrets hub, base et CA partagée

Générer des secrets stables pour la durée du lab :

```bash
export TOKEN="$(openssl rand -hex 32)"
export PGPASSWORD="$(openssl rand -hex 16)"
export REGION_KEY="$(openssl rand -hex 32)"

kubectl -n poddy-system create secret generic poddy-auth \
  --from-literal=token="$TOKEN" --dry-run=client -o yaml | kubectl apply -f -

kubectl -n poddy-system create secret generic poddy-postgres \
  --from-literal=password="$PGPASSWORD" --dry-run=client -o yaml | kubectl apply -f -

kubectl -n poddy-system create secret generic poddy-database \
  --from-literal=database-url="postgres://poddy:${PGPASSWORD}@poddy-postgres:5432/poddy?sslmode=disable" \
  --dry-run=client -o yaml | kubectl apply -f -

kubectl -n poddy-system create secret generic poddy-desktop \
  --from-literal=desktop-secret="$(openssl rand -hex 32)" \
  --dry-run=client -o yaml | kubectl apply -f -

kubectl -n poddy-eu create secret generic poddy-eu-region-key \
  --from-literal=region-key="$REGION_KEY" \
  --dry-run=client -o yaml | kubectl apply -f -
```

Le hub et la région doivent partager la même CA SSH, sinon les certificats
émis par le hub ne sont pas acceptés dans les workspaces régionaux.

```bash
ssh-keygen -q -t ed25519 -N '' -f /tmp/poddy-ha-ca
for ns in poddy-system poddy-eu; do
  kubectl -n "$ns" create secret generic poddy-ssh-ca \
    --from-file=ssh-ca-key=/tmp/poddy-ha-ca \
    --dry-run=client -o yaml | kubectl apply -f -
done

ssh-keygen -q -t ed25519 -N '' -f /tmp/poddy-ha-host-key
kubectl -n poddy-system create secret generic poddy-host-key \
  --from-file=ssh_host_ed25519_key=/tmp/poddy-ha-host-key \
  --dry-run=client -o yaml | kubectl apply -f -
```

La clé d'hôte SSH stable évite de casser `known_hosts` quand un replica du hub
redémarre. Le Secret agent du chart est déjà partagé par tous les replicas ;
ne pas le remplacer par une valeur aléatoire à chaque upgrade.

## 4. PostgreSQL et templates

```bash
kubectl apply -f deploy/demo/postgres.yaml
kubectl -n poddy-system rollout status statefulset/poddy-postgres --timeout=300s

helm upgrade --install poddy-templates deploy/helm/poddy-templates \
  -n poddy-eu-workspaces --wait --timeout 5m
```

## 5. Hub HA avec la région `eu`

```bash
helm upgrade --install poddy deploy/helm/poddy -n poddy-system \
  --set image.repository=poddy \
  --set image.tag=lab \
  --set image.pullPolicy=IfNotPresent \
  --set auth.existingSecret=poddy-auth \
  --set auth.tokenAdmin=true \
  --set database.existingSecret=poddy-database \
  --set database.autoMigrate=true \
  --set replicaCount=3 \
  --set desktop.existingSecret=poddy-desktop \
  --set ssh.enabled=true \
  --set ssh.publicHost=127.0.0.1 \
  --set ssh.publicPort=30022 \
  --set ssh.existingHostKeySecret=poddy-host-key \
  --set ssh.ca.existingSecret=poddy-ssh-ca \
  --set workspaceNamespace=poddy-workspaces \
  --set createWorkspaceNamespace=false \
  --set-string regions[0].name=eu \
  --set-string regions[0].displayName=Europe \
  --set-string regions[0].key="$REGION_KEY" \
  --set-string regions[0].edgeUrl="$EDGE" \
  --set regions[0].default=true \
  --set regions[0].lat=50.1109 \
  --set regions[0].lon=8.6821 \
  --wait --timeout 10m
```

Vérifier :

```bash
kubectl -n poddy-system get deploy poddy
kubectl -n poddy-system get pods -l poddy.io/component=portal -o wide
kubectl -n poddy-system get pdb
```

Trois pods portal doivent être `Running`, répartis sur le nœud disponible (kind
mono-nœud ne peut pas garantir l'anti-affinité de nœud, mais le PDB et les
Leases sont bien créés).

## 6. Région `eu`

```bash
helm upgrade --install poddy-eu deploy/helm/poddy -n poddy-eu \
  --set fullnameOverride=poddy-eu \
  --set image.repository=poddy \
  --set image.tag=lab \
  --set image.pullPolicy=IfNotPresent \
  --set auth.token=region-internal \
  --set auth.tokenAdmin=false \
  --set regionManager.enabled=true \
  --set regionManager.name=eu \
  --set regionManager.hubUrl=http://poddy.poddy-system.svc.cluster.local \
  --set regionManager.existingSecret=poddy-eu-region-key \
  --set workspaceNamespace=poddy-eu-workspaces \
  --set createWorkspaceNamespace=false \
  --set defaultTemplate=base \
  --set ssh.enabled=true \
  --set ssh.publicHost=127.0.0.1 \
  --set ssh.publicPort=30022 \
  --set ssh.ca.existingSecret=poddy-ssh-ca \
  --wait --timeout 10m
```

`hubUrl` est interne au cluster : le region manager transforme `http` en `ws`
et ajoute `/api/internal/region/tunnel`. Le hub doit être joignable depuis le
namespace `poddy-eu` par le Service `poddy` du namespace `poddy-system`.

Vérifier le tunnel :

```bash
kubectl -n poddy-eu logs deploy/poddy-eu --tail=50
kubectl -n poddy-system logs deploy/poddy --tail=100 | grep -i 'region tunnel'
```

Attendu : `region tunnel connected to ... as eu` côté région et
`region tunnel connected: eu` côté hub.

## 7. Port-forwards locaux

Trois port-forwards dans des terminaux séparés :

```bash
kubectl -n poddy-system port-forward --address 127.0.0.1 svc/poddy 30080:80
kubectl -n poddy-eu port-forward --address 127.0.0.1 svc/poddy-eu 30082:80
kubectl -n poddy-system port-forward --address 127.0.0.1 svc/poddy-ssh 30022:2222
```

Le Service SSH n'existe que sur le hub. La région n'ouvre aucun listener SSH.

```bash
curl -fsS "$HUB/healthz"
curl -fsS -H "Authorization: Bearer $TOKEN" "$HUB/api/regions" | jq
```

Attendu : `eu` avec `"available": true`. La valeur `edgeUrl` doit apparaître
dans la configuration de la région.

## 8. Workspace et contrôle hub

```bash
export WS=edge-lab
curl -fsS -X POST "$HUB/api/workspaces" \
  -H "Authorization: Bearer $TOKEN" \
  -H 'Content-Type: application/json' \
  -d "{\"name\":\"$WS\",\"template\":\"base\",\"region\":\"eu\"}" | jq

kubectl -n poddy-eu-workspaces wait --for=condition=Ready \
  pod/poddy-$WS-0 --timeout=300s

curl -fsS -H "Authorization: Bearer $TOKEN" \
  "$HUB/api/workspaces/$WS" | jq '{name,region,phase}'
```

Attendu : `region=eu`, `phase=Running`, et le pod dans
`poddy-eu-workspaces`, pas dans `poddy-workspaces`.

## 9. Edge régional

Le hub doit répondre par une redirection `307` vers l'edge, avec un ticket
signé court dans l'URL. L'edge le transforme en cookie HttpOnly puis redirige
vers l'URL propre.

```bash
curl -sS -D /tmp/poddy-edge-headers -o /dev/null \
  -H "Authorization: Bearer $TOKEN" \
  "$HUB/api/workspaces/$WS/code/"
grep -i '^HTTP/\|^location:' /tmp/poddy-edge-headers
```

Attendu : `HTTP/1.1 307` et une `Location` qui commence par `$EDGE`.

Suivre la redirection comme un navigateur :

```bash
curl -sS -L \
  -c /tmp/poddy-edge.cookies -b /tmp/poddy-edge.cookies \
  -H "Authorization: Bearer $TOKEN" \
  -o /tmp/poddy-edge.html \
  -w 'edge HTTP %{http_code}\n' \
  "$HUB/api/workspaces/$WS/code/"
```

Attendu : `edge HTTP 200`. Le fichier de cookies contient un cookie
`poddy_edge_code`.

Vérifier que le payload desktop annonce l'edge et un ticket :

```bash
curl -fsS -X POST "$HUB/api/workspaces/$WS/desktop" \
  -H "Authorization: Bearer $TOKEN" > /tmp/poddy-desktop.json

python3 - <<'PY'
import base64, json, urllib.parse
url = json.load(open('/tmp/poddy-desktop.json'))['url']
raw = urllib.parse.parse_qs(urllib.parse.urlparse(url).query)['payload'][0]
raw += '=' * (-len(raw) % 4)
payload = json.loads(base64.urlsafe_b64decode(raw))
print(json.dumps({k: payload.get(k) for k in
                  ('transport', 'connectApi', 'workspace', 'sshHost', 'sshPort')}, indent=2))
print('connectTicket:', 'present' if payload.get('connectTicket') else 'missing')
PY
```

Attendu : `transport=portal`, `connectApi=http://127.0.0.1:30082`,
`connectTicket=present`. Le client desktop peut alors ouvrir `/api/desktop/ssh`
directement sur l'edge régional.

Sans `edgeUrl`, le même payload retourne `connectApi=""` et tout le trafic
data-plane passe par le tunnel hub → région. C'est le fallback à ne pas casser.

## 10. Desktop SSH cross-replica

Le script crée un workspace temporaire dans la région `eu`, demande un ticket,
enrôle une clé éphémère et teste SSH à travers chaque pod portal, y compris les
replicas qui ne possèdent pas le tunnel.

```bash
KUBECONFIG="$KUBECONFIG" \
PODDY_PORTAL_URL="$HUB" \
PODDY_TOKEN="$TOKEN" \
HUB_NS=poddy-system \
HUB_RELEASE=poddy \
REGION_NAME=eu \
./scripts/test-desktop-lab.sh
```

Attendu : `desktop transport is portal`, puis un `PASS` pour chaque pod portal
et `desktop lab test PASSED`. Le script supprime le workspace et la clé.

## 11. Perte d'un replica

```bash
POD=$(kubectl -n poddy-system get pods \
  -l poddy.io/component=portal \
  -o jsonpath='{.items[0].metadata.name}')
kubectl -n poddy-system delete pod "$POD"
kubectl -n poddy-system rollout status deploy/poddy --timeout=300s
```

Pendant et après le redémarrage :

```bash
kubectl -n poddy-system get pods -l poddy.io/component=portal
kubectl -n poddy-system get leases | grep -E 'poddy-(tun|region)'
kubectl -n poddy-eu logs deploy/poddy-eu --tail=30
KUBECONFIG="$KUBECONFIG" PODDY_PORTAL_URL="$HUB" PODDY_TOKEN="$TOKEN" \
  REGION_NAME=eu ./scripts/test-desktop-lab.sh
```

Attendu : les Leases de tunnel sont repris, la région se reconnecte, et le test
desktop repasse sur les replicas restants puis sur le nouveau. Si le pod
supprimé possédait le tunnel `eu`, les requêtes arrivant sur les autres
replicas sont forwardées au nouveau propriétaire via `/api/internal/dial` ;
aucun sticky routing n'est nécessaire.

## 12. Nettoyage

```bash
helm uninstall poddy-eu -n poddy-eu
helm uninstall poddy -n poddy-system
helm uninstall poddy-templates -n poddy-eu-workspaces
kubectl delete -f deploy/demo/postgres.yaml
kind delete cluster --name "$CLUSTER"
rm -f "$KUBECONFIG" /tmp/poddy-edge.cookies /tmp/poddy-edge.html \
  /tmp/poddy-edge-headers /tmp/poddy-desktop.json \
  /tmp/poddy-ha-ca /tmp/poddy-ha-ca.pub \
  /tmp/poddy-ha-host-key /tmp/poddy-ha-host-key.pub
```

## Dépannage

| Symptôme | Vérifier |
|----------|----------|
| `eu` reste `available: false` | `regionManager.hubUrl`, logs `poddy-eu`, connectivité region → Service hub, clé `REGION_KEY` identique. |
| La région ne se connecte pas | Le hub doit exposer `/api/internal/region/tunnel` et accepter les upgrades WSS. |
| `403` sur l'edge | CA ou clé de région différente entre hub et région ; ticket expiré ; `edgeUrl` pointe sur le mauvais port-forward. |
| Desktop OK sur un replica, KO sur un autre | `desktop.existingSecret` non partagé ou Secret modifié après le démarrage ; CA SSH non partagée. |
| Workspaces régionaux en `Pending` | Pas de StorageClass par défaut dans kind ; vérifier `kubectl get storageclass`. |
| Workspace dans le mauvais namespace | Création sans `region=eu` ou région par défaut mal configurée. |
| `connection refused` sur `$HUB` | Port-forward hub arrêté. |
| `connection refused` sur `$EDGE` | Port-forward région arrêté, ou `edgeUrl` configuré avant que le Service existe. |

## Ce que ce lab ne couvre pas

- Perte d'un nœud kind : utiliser un cluster multi-nœuds.
- Bascule PostgreSQL : le manifest de démo est mono-instance. En production,
  utiliser une base managée ou un opérateur avec sauvegardes et failover.
- Bascule d'un workspace entre régions : pas de failover automatique ; le
  placement est explicite à la création.
- Charge réelle : le lab valide le routage et la reprise, pas les limites de
  débit ou la latence inter-régions.
