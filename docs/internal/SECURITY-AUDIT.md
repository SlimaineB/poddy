# Audit sécurité Poddy — avant production

> Dernière mise à jour : 2026-12-08
>
> Périmètre : code Go, manifests Kubernetes, chart Helm, scripts de workspace.
> Méthode : revue manuelle et tests ciblés (`go test -race ./...`, sonde
> temporaire sur `internal/templates`), sans scan CVE automatisé
> (`govulncheck` indisponible : binaire go1.26 face à un module go1.27).
>
> Hypothèse de déploiement : **la plateforme publie les templates** ; les
> utilisateurs finaux créent seulement des workspaces à partir de ces
> templates. Les trous de validation de templates sont donc un risque
> plateforme/supply-chain, pas une escalade directe user→user.

## Synthèse

| Sévérité | Sujet | État |
| --- | --- | --- |
| Critique | Jeton agent de workspace → tokens OAuth du propriétaire | Corrigé (workspace partagé) |
| Élevé | `image` contrôlée par l'utilisateur à la création | À corriger |
| Élevé | `storageClass` libre dans les paramètres de template | Corrigé (allowlist) |
| Élevé | `cpu`/`memory`/`storage` écrasés après validation | À corriger (quota limite l'impact) |
| Élevé | Validation de pod trop permissive (hostPath, SA, root…) | À durcir côté plateforme |
| Élevé | Mode sans authentification activable par erreur | Garde-fou Helm ; à durcir |
| Élevé | Clé agent/desktop aléatoire par réplique en HA | Clé stable générée par Helm si SSH actif |
| Moyen | `postgresShareSecret` peut retomber sur `DatabaseURL` | À corriger |
| Moyen | Tokens OAuth injectés dans l'environnement du pod | Résiduel assumé |
| Moyen | Ticket desktop TTL 12 h, non lié à la clé, logs debug | À durcir |
| Moyen | Confiance `X-Forwarded-*`, cookies `Secure` conditionnels | À documenter |
| Moyen | Pas de limitation sur `/login`, token en query | À corriger |
| Faible | Collisions `workspaceNamePrefix`, divers | À surveiller |

## Détail des constats

### 1. Critique — le jeton agent partagé exposait les tokens du propriétaire

Le conteneur `workspace` est traité comme un conteneur d'authentification
externe (`internal/k8s/podenv.go`) : il reçoit `PODDY_AGENT_TOKEN` via
`setEnvFromSecret` et monte le Secret `pd-agent-<workspace>` en `0444`. Ce
jeton, signé avec `{workspace, owner, kind:"workspace-agent"}`, permet
d'appeler les endpoints `external-auth` du portail, qui renvoient les tokens
OAuth de `claims.Owner` (`internal/server/externalauth.go`).

Conséquence : un collaborateur ayant un accès interactif (partage, grant,
terminal, IDE, port) pouvait lire le jeton et récupérer les identifiants Git /
OAuth du propriétaire. L'image de base accorde en plus
`dev ALL=(ALL) NOPASSWD:ALL` (`scripts/poddy-ssh-start`), donc les permissions
de fichier ne protègent rien : le pod est un domaine de confiance unique.

**Correction appliquée** : `workspaceAuth` refuse désormais (HTTP 403) toute
récupération de credentials externes quand le workspace est partagé
(`workspaceShared`, `internal/server/externalauth.go`). Sont considérés comme
partagés : les `AccessShare`/`AccessGrant` actifs et tout partage HTTP
(`k8s.Share`). Test de non-régression dans `internal/server/externalauth_test.go`.

**Résiduel** : les variables d'environnement issues de `ExternalAuth.Prepare`
(ex. `MOCK_TOKEN`) sont injectées à la **création** du pod. Si le propriétaire
partage ensuite le workspace, ces valeurs sont déjà présentes dans
l'environnement. Ne pas partager un workspace contenant des secrets, ou
re-créer le pod au partage, ou passer à un proxy Git / des tokens par session.

### 2. Élevé — image contrôlée par l'utilisateur

`CreateRequest.Image` est accepté tel quel par le handler de création
(`internal/server/workspaces.go`) puis utilisé dans `resolveTemplate`
(`internal/k8s/workspaces.go`) : `image := req.Image`. Seuls les champs
`ExternalAuth*` sont retirés. `rewritePodImages`
(`internal/templates/image.go`) ne réécrit que si un miroir est configuré.
Un utilisateur peut donc exécuter une image arbitraire (donc du code) avec le
token agent du workspace.

Recommandation : ignorer `req.Image` (garder l'image du template) ou n'accepter
que les images d'une allowlist de registres.

### 3. Élevé — `storageClass` libre

Le paramètre `storageClass` du template est une chaîne libre
(`internal/templates/files/base/template.yaml`) et `createPVC`
(`internal/k8s/storage.go`) ne validait rien. Un utilisateur pouvait demander
un StorageClass arbitraire (coût, provisioning, classes privilégiées).

**Correction appliquée** : allowlist opérateur `PODDY_STORAGE_CLASSES`
(`--storage-classes`, valeur Helm `workspace.storageClasses`). La validation
`Manager.validateStorageClass` est appliquée dans `resolveTemplate` **et**
`createPVC` : vide autorisé ; le StorageClass par défaut de l'admin est
toujours accepté ; sinon le nom doit figurer dans l'allowlist. Allowlist vide =
tout StorageClass explicite refusé. Tests dans
`internal/k8s/storage_class_test.go`.

### 4. Élevé — overrides de ressources après validation

`req.CPU`, `req.Memory`, `req.Storage` écrasent les paramètres validés après
`tmpl.Resolve` (`internal/k8s/workspaces.go`), sans repasser par
`validateParameterValue`. Le quota et l'admission Kubernetes limitent l'impact,
mais la validation de template est contournée.

Recommandation : réinjecter ces valeurs via `Resolve`/`validateParameterValue`
ou refuser les overrides hors paramètres déclarés.

### 5. Élevé — validation de pod trop permissive (plateforme/supply-chain)

Sonde temporaire (supprimée) : `hostPath`, `serviceAccountName` +
`automountServiceAccountToken`, `runAsUser: 0` +
`allowPrivilegeEscalation`, et volumes `NFS` sont acceptés ;
`allowedSecrets: nil` autorise tous les Secrets ; une allowlist vide `[]`
refuse bien. Les templates étant publiés par la plateforme, le risque est
qu'un template malveillant ou mal revu monte `pd-agent-<victime>` ou
`poddy-agent`, ou exécute en root.

Recommandation : dans `internal/templates/security.go`, refuser
`hostPath`/`nfs`/`csi`/`projected`, exiger
`automountServiceAccountToken: false`, exiger un utilisateur non-root,
`allowedSecrets` par défaut en refus, et vérifier le quoting de tous les
paramètres.

### 6. Élevé — mode sans authentification

`internal/server/auth.go` laisse tout passer si aucun mécanisme n'est
configuré ; `currentIdentity` renvoie `Method:"none"` avec `isAdmin=true`.
Le chart Helm échoue si ni `auth.token`, ni `existingSecret`, ni OIDC n'est
fourni, mais un déploiement manuel peut l'activer par erreur.

Recommandation : refuser le démarrage sans auth hors mode démo explicite.

### 7. Élevé — clés aléatoires par réplique en HA

`agentSecret` et `desktopSecret` retombent sur une clé aléatoire par process
si `AgentKey`/`ExternalAuthKey`/`OIDCSessionKey`/`DesktopSecret` sont vides.
En multi-réplique, les jetons émis par une réplique sont rejetés par les
autres. `values.yaml` documente la clé stable requise ; `secret-agent.yaml`
génère une clé stable si `ssh.enabled`. Vérifier aussi `desktop.secret` en HA.

### 8. Moyen — `postgresShareSecret` et `DatabaseURL`

La clé de signature des partages PostgreSQL peut retomber sur `DatabaseURL`
(`internal/app/helpers.go`), donc changer avec la base. Préférer
`ExternalAuthKey`/`OIDCSessionKey` explicites et documenter la rotation.

### 9. Moyen — tokens OAuth dans l'environnement du pod

`ExternalAuth.Prepare` injecte les tokens au démarrage. C'est pratique pour
les outils, mais tout process du pod (et tout collaborateur avec un shell) les
lit. Voir le résiduel du point 1.

### 10. Moyen — tickets desktop

TTL 12 h rejouable, ticket non lié à la clé, logs de debug d'enrôlement.
Réduire le TTL, journaliser sans secret, et lier le ticket à la clé/au
workspace si possible.

### 11. Moyen — proxy et cookies

`X-Forwarded-Host`/`X-Forwarded-Proto` sont trustés ; les cookies ne sont
`Secure` que si `X-Forwarded-Proto=https`. Derrière un proxy non maîtrisé,
risque de redirection/vol de session. Forcer `Secure` en production et
documenter la confiance proxy.

### 12. Moyen — limitation de débit et token en query

Pas de limitation sur `/login` ; le jeton admin peut être passé en query
(`?token=`), donc dans les logs. Ajouter un rate-limit et préférer l'en-tête
ou un cookie.

### 13. Faible

- Collision `workspaceNamePrefix` : `a`+`b-c` et `a-b`+`c` donnent `a-b-c`
  (DoS par « already exists », pas d'accès croisé).
- `safeNext`, `shellQuote`, `install_environment`, `chown -R` si
  `workspacePath:/`, `ps` dans le terminal : à surveiller.
- `VerifyIdentity` n'exige pas de clé non vide (défense en profondeur) ;
  `region.Parse` l'exige déjà.

## Points solides

- Comparaison de jetons en temps constant, HMAC/AES-GCM, clé agent dérivée par
  workspace + `Kind`, OIDC PKCE/state/nonce + `safeNext`.
- CLI : PKCE S256, code à usage unique, révocation, rate-limits.
- Partages : jetons `crypto/rand`, portée workspace + chemin.
- `regionControlPlane` exige `claims.Admin` ; `region.Parse` exige une clé.
- `mergeLabels` bloque les préfixes `poddy.io/` et `app.kubernetes.io/`.
- Collision de nom : `m.create` renvoie « already exists » sans écraser.
- `security.go` vérifie déjà hostNetwork/PID/IPC, host ports, sysctls,
  seccomp `Unconfined`, Secrets via `env`/`envFrom`, PVC `poddy-` inattendus.

## Robustesse et concurrence

Constats hors sécurité des accès, avec l'état après cette passe.

### Corrigé — quota atomique à la création

Le contrôle de quota était un `read-then-create` : deux créations concurrentes
du même utilisateur pouvaient dépasser le quota. La création prend désormais un
verrou par propriétaire et par équipe (`Server.lockQuota`,
`internal/server/quota.go`), puis **recalcule** `quotaGuard` sous le verrou
(`internal/server/workspaces.go`). Les clés sont acquises dans un ordre trié
pour éviter les interblocages. `quota.Postgres.Lock`
(`internal/quota/postgres.go`) utilise `pg_advisory_lock` sur une connexion
dédiée (multi-réplique) ; `quota.Memory.Lock` un sémaphore par clé
(mono-process). Tests : `TestQuotaConcurrentCreates`,
`TestMemoryLockSerializes`.

### Corrigé — `rbac.Load` une seule fois par process

`PostgresStore.Load` faisait un `INSERT ... ON CONFLICT` puis un `EXISTS` à
chaque requête. `ensureOnce` (`internal/rbac/postgres.go`) ne sème le tenant et
le document qu'une fois, avec retry en cas d'erreur ; le chemin courant ne fait
plus que lire. `Update` reste transactionnel.

### Corrigé — lectures d'accès et de partages ciblées

`access.Load` et `ShareStore.Load` scannaient tout le namespace. Un chemin
`LoadWorkspace`/`ListWorkspace` filtre désormais sur le workspace demandé
(`internal/access/{access,postgres}.go`, `internal/access/remote/remote.go`,
`internal/k8s/{access,shares}.go`, `internal/metadata/share.go`) et est utilisé
par l'authentification externe, le RBAC, les ports, le bastion et l'état de
région. Les listings complets restent volontairement utilisés pour les vues
globales (topologie, filtrage de la liste des workspaces, inactivité) : ce sont
des lectures d'administration, pas le chemin chaud.

### Résiduel — verrou de workspace non renouvelé

Le Lease `poddy-lock-<workspace>` a une durée de 120 s
(`internal/k8s/lock.go`) sans renouvellement : une opération légitime de plus
de 2 minutes peut perdre le verrou et laisser une seconde réplique agir.
Renouveler le Lease pendant l'opération, ou augmenter la durée selon le pire
cas observé.

### Résiduel — écriture du jeton agent non atomique

`RunAgentTokenRefresh` écrit `/var/lib/poddy/agent-token` via `os.WriteFile`
(`internal/tunnel/agent.go`). Un lecteur concurrent peut voir un fichier
tronqué. Écrire dans un fichier temporaire puis `rename` atomique.

### Résiduel — arrêt gracieux court

L'arrêt du portail utilise un timeout de 10 s (`internal/app/app.go`) : les
sessions SSH/WebSocket longues sont coupées. Augmenter le timeout ou drainer
explicitement les connexions longues avant `Shutdown`.

### Résiduel — pas de deadline systématique

Les appels Kubernetes et certaines requêtes PostgreSQL n'ont pas de deadline
systématique. Un backend lent peut immobiliser une requête HTTP. Ajouter des
timeouts par opération (contexte dérivé) et un budget global de requête.

### Résiduel — limitation de débit partielle

La limitation de débit reste partielle (CLI, quelques endpoints). Ajouter un
rate-limit global par IP/identité au niveau du portail ou de l'ingress.

## Suivi recommandé

1. Restreindre `image` et les overrides de ressources.
2. Durcir `security.go` et le quoting des templates.
3. Refuser le démarrage sans auth hors démo explicite.
4. Ajouter `govulncheck` au CI avec la bonne toolchain.
5. Pour le partage multi-tenant fort : retirer `sudo` NOPASSWD ou déporter les
   credentials derrière un proxy Git / des tokens par session.
