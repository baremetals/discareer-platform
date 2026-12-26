discareer-platform/
├── README.md
├── docs/adr/                              # Architecture Decision Records
│
├── platform/                              # LAYER 1: Shared Foundation (own TF state: platform-{env}.tfstate)
│   ├── terraform/
│   │   ├── bootstrap/                     # Remote state bucket + lock (run once)
│   │   ├── modules/                       # Reusable org modules (vpc, eks/aks, sqs-dlq, irsa-role, service-db)
│   │   └── environments/{dev,prod}/       # VPC, EKS/AKS, OIDC, base RDS, Ingress, DNS/TLS
│   └── k8s/                               # Cluster add-ons (ArgoCD, External Secrets, OTel/Prometheus/Grafana/Loki)
│
├── services/                              # LAYER 2: Self-Contained Services (each has its OWN TF state + K8s!)
│   ├── core-api/
│   │   ├── src/
│   │   ├── migrations/
│   │   ├── tests/
│   │   ├── Dockerfile
│   │   ├── infra/terraform/               # core-api state: ECR, IRSA role, Secrets, DB (reads platform outputs)
│   │   └── deploy/                        # K8s manifests / Helm values (Deployment, Service, HPA, PDB, NetPol)
│   │
│   ├── billing-service/
│   │   ├── src/
│   │   ├── migrations/
│   │   ├── tests/
│   │   ├── Dockerfile
│   │   ├── infra/terraform/               # billing state: SQS + DLQ, IRSA role, ECR, Secrets, DB
│   │   └── deploy/                        # K8s manifests + KEDA ScaledObject (scales on queue depth)
│   │
│   ├── ai-service/
│   │   ├── src/ ...
│   │   ├── infra/terraform/               # ai state: IRSA role, Secrets (Gemini), ECR, Redis
│   │   └── deploy/
│   │
│   └── worker-service/
│       └── ...
│
├── packages/                              # Thin shared contracts (events/, observability/) + shared Helm chart
├── local/                                 # £0 local K8s cluster (kind/k3d) + Makefile
└── .github/workflows/                     # Path-filtered CI/CD per service & platform
