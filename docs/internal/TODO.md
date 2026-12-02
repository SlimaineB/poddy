# TODO

Idées notées pour plus tard.

## ⚠️ Haute priorité — corrigé d'urgence

- [x] **Supprimer l'usage du Secret `poddy-access` pour l'état d'accès/présence mutable.**
      Un Secret Kubernetes n'est pas fait pour être réécrit en continu (heartbeat présence toutes les 30 s, requêtes d'accès, approbations, révocations). Cela génère une pression inutile sur l'API server et etcd, et expose des données sensibles de manière inappropriée.
      Problème identifié dans `internal/k8s/access.go` : le document `AccessState` (requests, grants, presence) est persisté dans la clé `access.json` du Secret `poddy-access` du namespace workspace, partagé portail/bastion.
      Corrigé : nouvel état PostgreSQL (`access_requests`, `access_grants`, `access_presence`) via `internal/access`, partagé portail/bastion ; repli mémoire pour un seul replica sans base de données.
- [x] **Sortir les quotas du ConfigMap RBAC.**
      Les quotas utilisateur/équipe étaient stockés dans le document RBAC puis recopiés dans PostgreSQL. Ils sont désormais portés par `internal/quota` (`user_quotas`, `team_quotas`) ; le ConfigMap ne garde que les rôles et l'appartenance aux équipes. Migration one-time depuis l'ancien ConfigMap au démarrage.

## Multi-cluster / multi-region

- [x] Une seule UI pour plusieurs clusters Kubernetes / régions.
- [x] Plusieurs provisioners (un par cluster) et plusieurs SSH bastions.
- [x] Registre de clusters : URL du region manager, clé partagée, URL du bastion, région.
- [x] Choisir la région à la création d'un workspace.
- [ ] Placement automatique selon la charge ou la capacité.
- [x] Gérer RBAC, état des workspaces, audit et suppressions à travers les clusters.
- [x] Prévoir le routage terminal/VS Code/SSH vers le bon bastion.
- [x] Documenter le comportement en cas de cluster indisponible (dégradation partielle, pas de failover automatique).
- [x] Valider 2 clusters kind isolés sans peering (hub + eu) : tunnel WSS région → hub, workspace `region=eu`, SSH desktop et terminal via le tunnel région. Voir `RUNBOOK-ha-multi-region-kind.md`.
- [x] Valider le hub HA (`replicaCount: 3`) avec une région et l'edge régional sur kind : Leases, forwarding cross-replica, tickets desktop stables, redirection edge. Voir `RUNBOOK-ha-multi-region-kind.md`.

## Authentification

- [x] Ajouter un exemple complet Okta pour l'OIDC (issuer, scopes, groupes, redirect URL).

## Templates

- [x] Ajouter le paramètre `gpu` aux templates intégrés, avec quota GPU en nombre de devices et comptage de toute ressource dont le nom contient `gpu`.
- [x] Permettre d'éditer les paramètres existants d'un workspace depuis **Details → Custom fields**, avec validation template, quota et recréation du pod si nécessaire.
- [ ] Simplifier et uniformiser les templates.
- [ ] Cacher les variables d'environnement communes.
- [ ] Mutualiser les fragments communs (base, env, volumes, sécurité).
- [ ] Intégrer les mutation policies et éviter la duplication entre templates.

## Observabilité

- [ ] Afficher les métriques CPU / RAM / disque par workspace.
- [ ] Historique et éventuellement alertes sur les ressources.
- [ ] Étudier metrics-server et/ou Prometheus comme source.

## Scalabilité (à revoir)

Constat : l'UI et le stockage d'état ne passent pas à l'échelle au-delà de quelques
dizaines de workspaces / sessions simultanées. À retravailler avant montée en charge.

- [ ] **Polling UI toutes les 5 s** : `load()` appelle `GET /api/workspaces`, qui liste
      tous les Pods du namespace workspace (`List` / `ListByOwner`). Coût constant même sans
      changement, multiplié par le nombre d'onglets ouverts. Envisager un polling adaptatif,
      des événements/watch, ou un cache côté serveur.
- [x] **Présence hors etcd** : heartbeat toutes les 30 s par session active
      (`trackPresence` / `markPresence`). L'état vit désormais dans PostgreSQL
      (`poddy.access_presence`) et non plus dans le Secret `poddy-access` : un heartbeat
      met à jour une seule ligne au lieu de réécrire tout le document.
- [ ] **Cache `presenceLast` par instance** : le throttle de présence est en mémoire dans
      chaque replica du portail. Derrière un load balancer, le heartbeat devient irrégulier
      selon l'instance qui répond. À partager si plusieurs replicas.
- [ ] **Suppression de workspace** : plusieurs écritures (accès + shares) par suppression ;
      regrouper/limiter.
- [x] **Choix PostgreSQL vs Kubernetes** : l'accès/présence est désormais porté par
      PostgreSQL (avec TTL), plus par un Secret Kubernetes.
- [ ] **Objectif** : décharger l'API server et etcd pour que le portail reste fluide avec
      plusieurs centaines de workspaces et de sessions.

## Cycle de vie des workspaces

- [ ] Détecter le temps d'inactivité d'un workspace (terminal, VS Code, SSH, accès aux ports) et l'afficher dans l'UI.

## Fiabilité SSH

- [x] Rendre le process sshd plus fiable pendant les pics mémoire.
- [x] Isoler l'agent dans un sidecar.
- [x] Retirer la protection OOM de sshd (plus de `SYS_RESOURCE`); accepter la reconnexion après un OOM.
- [ ] Remplacer sshd par un serveur d'exécution dans le conteneur principal.

## Port forwarding

- [x] Détecter automatiquement les ports en écoute dans le workspace et les remonter au portail (port, protocole), avec déclaration manuelle en secours.
- [x] Ajouter une section "Ports" par workspace : liste, état, URL et bouton "Ouvrir dans le navigateur".
- [x] Ouvrir les ports dans une fenêtre dédiée depuis la carte du workspace, tout en gardant la section dans le détail.
- [x] Proxyfier les apps HTTP avec authentification devant chaque port et contrôle RBAC du workspace.
- [x] Router les ports via le hub central vers la région propriétaire du workspace.
- [ ] Gérer le partage : propriétaire, utilisateurs authentifiés ou public, avec audit et révocation immédiate.
- [ ] Fournir une URL stable par workspace/port (sous-domaine `port--workspace--user` avec wildcard DNS/TLS, ou path proxy).
- [ ] Supporter le TCP brut (base de données, serveur de dev) via tunnel SSH `-L` ou une CLI dédiée.
- [ ] Gérer les applications qui génèrent des URLs absolues (les WebSockets et le HMR fonctionnent avec des URLs relatives).
- [x] Fermer automatiquement les forwards à l'arrêt/suppression du workspace.
- [ ] Fermer les forwards après inactivité.
- [x] Documenter les limites (binding sur `127.0.0.1`, URLs absolues, sécurité) et les alternatives SSH.

## Réduction des coûts

- [x] Mise en veille par inactivité : seuil global `PODDY_IDLE_TIMEOUT`, override par workspace, présence terminal/IDE/SSH/ports et garde CPU pour les jobs longs. Le PVC est conservé.
- [x] Bouton **Keep running** par workspace pour désactiver explicitement l'arrêt automatique (batchs longs ou peu gourmands en CPU).
- [x] Wake-on-VS Code : le portail et l'extension démarrent un workspace arrêté avant d'ouvrir la session desktop.
- [ ] Détecter la frappe et le trafic réseau réels (les heartbeats de présence ne distinguent pas une session ouverte d'une session active).
- [ ] Étudier une détection d'inactivité via eBPF et/ou les sessions SSH, avec seuils configurables par template ou par workspace.
- [ ] Wake-on-SSH / Wake-on-Web : intercepter une connexion SSH ou un clic navigateur alors que le workspace est arrêté, redémarrer le Pod en arrière-plan via une Gateway/Proxy en Go, puis ouvrir la session sans passer par le portail.
- [ ] Calculateur de coût en temps réel : afficher sur le tableau de bord utilisateur/admin le coût du workspace à partir de sa quote-part CPU/RAM et du prix cloud configuré, pour encourager l'extinction des ressources.

## Collaboration & partage

- [ ] Workspace pair-programming : inviter un collègue via son identité OIDC dans un workspace existant, en lecture seule ou en écriture, en mappant ses clés SSH vers le même Pod via le bastion.
- [ ] Snapshot & partage de workspace : créer un instantané à chaud du PVC, générer un token/lien unique, puis recréer un workspace identique à partir du snapshot pour reproduire un bug.
- [ ] Définir les règles RBAC, l'audit et la révocation immédiate pour les accès collaboratifs et les liens de snapshot.

## Expérience développeur

- [ ] À compléter : la demande initiale était tronquée après « Expérience Développeur (D… ».

## Retours pilote EKS Auto Mode (2026-11)

Test sur EKS Auto Mode, chart 0.1.9 / image `bd75698` (migrations PG OK). Un portail unique
pilote bien 2 clusters EKS dans 2 régions (tunnels, routage, templates, régions). En revanche
les 2 régions du test « APE » étaient dans le même cluster EU : pas d'infra APE réelle
(VPC sans subnets publics taggés, pas de peering/TGW).

### P1 — bloquants rencontrés

- [x] **Service SSH LoadBalancer bloqué `<pending>`** : `ssh.service.type=LoadBalancer` +
      annotations AWS ne suffisent pas sur EKS Auto Mode, qui exige
      `spec.loadBalancerClass: eks.amazonaws.com/nlb` (les NLB du cluster qui marchent l'ont).
      Corrigé : `ssh.service.loadBalancerClass` (comme `http.service.loadBalancerClass`).
      En multi-région, le forwarding portal-native supprime même le besoin d'un
      LoadBalancer SSH par région.
- [ ] **Aucun template embarqué → install « vide »** : 0.1.9 n'embarque pas les templates
      (`defaultTemplate: base`). Le portail liste 6 templates mais toute création échoue tant
      que `poddy-templates` n'est pas installé. Attendu : dépendance/auto-install des
      templates, NOTES explicites, validation au démarrage (erreur claire si
      `defaultTemplate` introuvable), ou template `base` minimal embarqué.
- [ ] **Conflit Helm sur `poddy-rbac` au 2e upgrade** : `rbac.createConfigMap=true` (défaut)
      + portail qui écrit dans le ConfigMap → upgrade suivant :
      `Apply failed with 1 conflict: conflict with "poddy" using v1: .data.rbac.yaml`.
      Attendu : défaut `false` (seed one-shot), `helm.sh/resource-policy: keep`, ou séparer
      le seed du ConfigMap mutable.
- [ ] **OIDC discovery fatale au démarrage** : si l'IdP (Dex) n'est pas prêt ou si l'issuer
      change, le portail sort au démarrage et le rollout Helm timeout avec un message peu
      clair. Attendu : retry/backoff (cf. `metadata.OpenWithRetry`) ou readiness/event
      explicite, pas un crashloop silencieux.

### P2 — confort / prod

- [ ] **client-go QPS=5 / Burst=10 codés en dur** (`internal/k8s/client.go`) : limite les
      interactions (keys, PVC/state). Attendu : `PODDY_K8S_QPS` / `PODDY_K8S_BURST`
      configurables (défaut ~50/100) ; réduire/cacher les GET par requête interactive.
- [ ] **Registres non mirrorés (ECR)** : l'image workspace doit être accessible depuis le
      cluster (via ECR/`imageRegistryMap`) ; ça fonctionne mais à documenter dans l'exemple
      EKS/registre privé avec `imagePullSecrets`.
- [ ] **JetBrains (CLion / PyCharm) ne se connectent pas** : VS Code Desktop, terminal web,
      ports et VS Code Web passent (tunnel hub), mais les IDE JetBrains échouent. Investiguer
      JetBrains Gateway (SSH / JetBrains Tunneling) et documenter le contournement.

### Notes de test

- Desktop/SSH sans LB : `kubectl -n poddy-eu port-forward svc/poddy-eu-ssh 2222:2222`
  (région eu) et `2223:2222` (région ape), puis VS Code sur `token-eu-ws` / `token-ape-ws`.
  Le forwarding portal-native (SSH dans le portail → WSS région → port-forward pod)
  remplace ce contournement ; à valider sur un hub multi-replica avec un CA SSH partagé.
- Régions sans base : état d'accès/quotas in-memory (les workspaces owner fonctionnent,
  mais l'approbation admin inter-workspace n'est pas partagée avec le bastion). En prod
  multi-région, la même PG doit être joignable par toutes les régions.
- Webhook/admission, Ingress tunnel internet et NLB inutiles ont été supprimés faute
  d'infra APE (pas de subnets publics taggés).
- Points positifs : chart 0.1.9 / image `bd75698` cohérents, migrations PG OK, multi-région
  validé avec un seul portail, desktop SSH OK.
