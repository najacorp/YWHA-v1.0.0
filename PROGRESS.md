<!-- coderabbit-ai-generated:v1 -->

<!-- coderabbit-ai-generated:v1 -->

<!-- coderabbit-ai-generated-section:v1:f9225243428e94f858a5249d93a23545a4b874c16d04107360b6fa907d82bc7f -->

# Progresso do YWHA

## M1 · Instalação e acesso [VERIFICADO]

- Cenário: instalação Compose limpa em Linux amd64, com Caddy e CA local. Executado `./ywha up` e `./scripts/m1-identity`.
- A primeira reivindicação retornou HTTP 303 e abriu a visão geral (200); as próximas tentativas GET e POST retornaram 404.
- Após recriar web, worker e proxy, login e idioma PT-BR persistiram. Recuperar a senha pelo host invalidou a sessão e a senha anteriores.
- Duas conexões disputaram o token no teste Go; só uma criou a conta. `go test ./...` e `go vet ./...` passaram.
- Evidências: `evidence/M1-http.txt` e capturas Chromium 1440×900, formulário EN e visão geral PT-BR. O Preview usa uma instância local isolada.

<!-- coderabbit-ai-generated:v1 -->

<!-- coderabbit-ai-generated-section:v1:adf3c4f1499377975e6240ba7a9742a67b800ca27e7071dacf3b8a9fb6b92a4d -->

## M2 · Publicação HTML [VERIFICADO]

- Fluxo Chromium: publicar, enviar ZIP, confirmar origem/perfil/domínio, consultar andamento. Repetido por pasta.
- `curl --cacert CA --resolve DOMINIO:18443:127.0.0.1 https://DOMINIO:18443/` confirmou TLS local, HTTP 200 e cabeçalho de versão. As três páginas e quatro assets responderam nos dois domínios, simultaneamente.
- Hashes SHA-256 da pasta de importação permaneceram idênticos após a publicação.
- Evidências: `evidence/M2-http.txt` e três capturas PT-BR 1440×900. Domínios fictícios `.test` e CA privada; ACME e DNS públicos não foram exercitados.

<!-- coderabbit-ai-generated:v1 -->

<!-- coderabbit-ai-generated-section:v1:f3fd2f6827891f8391989bcf72220f902cd58294c82ab8fb6b207d568c0aa051 -->

## M3 · Operações recuperáveis [VERIFICADO]

- Executado `./scripts/m3-lifecycle` em Compose amd64. Remover um arquivo do staging simulou falha de V2. V1 respondeu HTTP 200 com o mesmo corpo e versão.
- V2 saudável respondeu HTTP 200 e exibiu o novo conteúdo. Restaurar V1 recuperou o corpo original. Cancelar um job em fila preservou a rota ativa.
- `SIGKILL` durante a preparação deixou o site ativo respondendo HTTP 200. Após o lease de 30 s expirar, o histórico registrou a interrupção e a retomada, e a nova versão assumiu a rota.
- Evidências: `evidence/M3-ciclo-de-vida.txt` e captura PT-BR 1440×900 da falha preservando a versão ativa.

<!-- coderabbit-ai-generated:v1 -->

<!-- coderabbit-ai-generated-section:v1:7037cc54e8999404267b18cc55d9bfe7d9a32a2b39a1c173b350e9933d33d535 -->

## M4 · Perfis de execução [PARCIAL]

- [VERIFICADO] PHP simples 8.4, Composer com lock, Rust e Next.js 16 por HTTPS local com cabeçalho de versão.
- [VERIFICADO] Duas respostas Next.js renderizaram horários diferentes no servidor. O Compose preservou o contador no volume entre duas versões.
- [VERIFICADO] Testes da configuração gerada cobrem ausência de portas no host, queda de capabilities, no-new-privileges, limites declarados e nomes persistentes de volume.
- [PENDENTE] O Docker do sandbox não consegue aplicar controladores CPU/RAM/PIDs. Um adaptador descartável de sandbox removeu exclusivamente limites dos comandos dessa instância de ensaio e forneceu a CA local aos builds; produção mantém os controles.
- Evidências: `evidence/M4-runtimes.txt` e `evidence/M4-tecnologias.png`. Repetição em VPS compatível: `./scripts/m4-runtimes php-simples php-composer rust-web compose-web next-app` em instância de teste.

<!-- coderabbit-ai-generated:v1 -->

<!-- coderabbit-ai-generated-section:v1:bafbaadc825dd726a483caf7e053185c2e21d71f8fbf4e145b20d5531d0a34ba -->

## M5 · Operação e recuperação [PARCIAL]

- [VERIFICADO] A consulta para domínio .test registrou DNS pendente. A nova consulta preservou a origem e a rota local HTTP 200.
- [VERIFICADO] O painel exibiu CPU, RAM e disco. O ensaio registrou a saída real do Docker, que retornou memória 0B / 0B neste sandbox; o painel não apresenta isso como medição válida.
- [VERIFICADO] `./scripts/m5-recovery`: `update` fez backup prévio e validou saúde. A restauração em diretório limpo reproduziu login, idioma, CA local, identificador ativo, corpo HTTP e arquivo persistente.
- [VERIFICADO] `TestEncryptedBackupRestoresDatabaseAndFiles` restaurou o backup age e rejeitou uma cópia corrompida.
- [PENDENTE] ACME público/de homologação, métricas de cgroup com cinco minutos de repouso/momento de build e recuperação com binário de uma release anterior. Veja `evidence/M5-recovery.txt`.

<!-- coderabbit-ai-generated:v1 -->

<!-- coderabbit-ai-generated-section:v1:901e5954bd8a49dbd5547fd4bd2033f41d8982a0b29f6817d85d6977af8cdb6b -->

## M6 · Idiomas e interface [VERIFICADO]

- Chromium compartilhado: visão geral PT-BR em 1440×900, revisão mobile EN em 393×850 e publicação móvel com HTTP 200.
- A troca de idioma preservou o passo, o nome e o domínio. Client width e scroll width coincidiram (378 px).
- Axe identificou a árvore sem foco; a correção passou na nova verificação. As telas auditadas retornaram zero violações. O teste de catálogos, plurais, negociação, números e renderização passou.
- Evidências: `evidence/M6-browser.txt` e três capturas. Guias operacionais PT-BR e EN em `docs/`.

<!-- coderabbit-ai-generated:v1 -->

<!-- coderabbit-ai-generated-section:v1:ffe5689bb916b4ae31439627977184c8364dd095950e5d8a4555b33f5840c225 -->

## M7 · Distribuição [VERIFICADO]

- O ZIP foi conferido e extraído em um diretório limpo, com utilitários executáveis e inventário de fontes, lockfiles, licenças, amostras e guias.
- A partir da cópia extraída: `cp .env.example .env`, `./ywha up`, reivindicação e publicação HTML. As três páginas e dois assets retornaram HTTP 200 com o identificador esperado, por TLS local.
- Regressão: `go test ./...`, `go vet ./...`, staticcheck e govulncheck passaram. As três imagens foram compiladas para arm64; a execução foi em amd64.
- Evidência: `evidence/M7-distribuicao.txt`. O SHA-256 é calculado sobre o ZIP entregue. Consulte as pendências M4 e M5 e `docs/DESVIOS.md` antes de implantar em produção.

<!-- /coderabbit-ai-generated:v1 -->

<!-- /coderabbit-ai-generated:v1 -->

<!-- /coderabbit-ai-generated:v1 -->

<!-- /coderabbit-ai-generated:v1 -->

<!-- /coderabbit-ai-generated:v1 -->

<!-- /coderabbit-ai-generated:v1 -->
