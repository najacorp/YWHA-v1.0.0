<!-- coderabbit-ai-generated:v1 -->

# Cobertura e limitações conhecidas

## Reproduzir no ambiente de referência

- **Linux amd64** foi executado no sandbox Ubuntu 26.04.1 LTS. O alvo Ubuntu Server 24.04 LTS com 2 vCPU/2 GiB/2 GiB swap precisa de ensaio próprio. Debian 12/13 e Ubuntu 22.04 são esperados compatíveis e não foram executados.
- **Runtime de projetos:** o daemon disponível não recebeu os controladores de cgroup v2. Um adaptador temporário do sandbox permitiu testar o HTTP real e a persistência, sem verificar a aplicação de limites. Em uma VPS de teste com controladores habilitados, use `./scripts/m4-runtimes php-simples php-composer rust-web compose-web next-app` e confira os limites com `docker inspect`.
- **TLS:** a CA interna em domínios .test foi verificada. Para ACME público, em uma VPS descartável com 80/tcp e 443/tcp+udp e um domínio que você controla, configure A/AAAA, publique, confirme a cadeia pública e a versão com `curl -vI https://DOMINIO/` e use **Verificar novamente**. Para homologação, aplique a URL de CA ACME de staging na configuração isolada do Caddy e valide separadamente com a raiz de staging. Não instale essa raiz em produção.
- **Métricas:** a fonte do host foi observada; o daemon retornou 0B / 0B para memória de contêiner. Repita `scripts/measure` em repouso (cinco minutos), no build e depois da limpeza. Para contar imagens, use a coluna de camadas únicas e conte cada camada compartilhada só uma vez; não some as linhas de tamanho total.
- **Operação:** a restauração em diretório limpo verificou acesso, versão HTTP e um arquivo persistente de projeto. O ensaio isolado de atualização a partir de um binário anterior e recuperação do backup com a versão anterior ainda é necessário.

## Pontos ainda limitados no produto

- Alguns diagnósticos mostram a família do erro e o código `diag.*`; a saída original fica no log. A interface usa UTC. A nova consulta DNS conserva o artefato, mas ainda não registra a mensagem exata de uma falha de renovação da CA.
- O catálogo apresenta a versão de manifesto e o tamanho local. A estimativa de download e de duração não está disponível quando não há metadados locais. A pré-checagem antes do pull cobre a reserva de 2 GiB/10%, sem estimar o tamanho total da imagem ainda ausente.
- PHP usa as imagens FrankenPHP fixadas. A lista de extensões é validada, mas extensões opcionais ausentes precisam estar instaladas na imagem. Rust usa a imagem fixada da ferramenta; instalação automática de bibliotecas de sistema e outros canais numéricos ainda não são suportados. Sem standalone, o Next.js usa `next start` e mantém a árvore de dependências de build.
- Compose aceita o subconjunto documentado nos guias e monta nomes de volumes estáveis; formatos expandidos de montagens e env_file, múltiplas redes externas e recursos que precisem de acesso ao host são rejeitados.
<!-- coderabbit-ai-generated:v1 -->

<!-- coderabbit-ai-generated-section:v1:eedf0e4f6e659cd323aa10d4003cad11add8aafb26df9d6db9665dc46582d03d -->

- A manutenção retém cinco artefatos recentes, preserva o ativo, descarta staging órfão e mantém até vinte logs recentes de no máximo 30 dias. A remoção de projetos pelo painel e a limpeza de caches Docker não estão disponíveis. O cancelamento preserva a origem para repetição. Os limites de intake e retenção ainda não são editáveis no painel.

<!-- /coderabbit-ai-generated:v1 -->
