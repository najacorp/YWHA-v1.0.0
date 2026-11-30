<!-- coderabbit-ai-generated:v1 -->

# Ambiente de construção

Auditoria inicial de 30 de novembro de 2026 (UTC).

| Item | Resultado |
| --- | --- |
| Sistema | Ubuntu 26.04.1 LTS, Linux amd64 |
| CPU e memória | 4 CPUs visíveis; cgroup limitado a 1 CPU e 8 GiB de memória; sem swap |
| Disco | 60 GiB livres no volume do workspace na auditoria inicial |
| Docker | Cliente/servidor 29.1.3, cgroup v2, daemon local dedicado; `docker run --rm hello-world` concluiu com sucesso em amd64 |
| Compose / Buildx | Compose v5.1.2; Buildx 0.30.1 instalado do repositório do Ubuntu |
| Go | Go 1.27.4, archive linux-amd64 verificado pelo SHA-256 do manifesto oficial |
| Rede | Download dos módulos Go e de imagens do Docker Hub observado |
<!-- coderabbit-ai-generated:v1 -->

<!-- coderabbit-ai-generated-section:v1:02fb3aab08d000ea234720b39f1a6e395995bbdf0ffe1ef229858c166b33b951 -->

| Navegador | Chromium compartilhado no Preview. Verificados primeiro acesso, publicação, site aberto, falha com versão ativa e revisão móvel. |

<!-- /coderabbit-ai-generated:v1 -->

O ambiente de referência é Ubuntu Server 24.04 LTS, 2 vCPU, 2 GiB RAM e 2 GiB swap. Os ensaios deste sandbox não são medições desse ambiente de referência.
