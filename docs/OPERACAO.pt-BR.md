<!-- coderabbit-ai-generated:v1 -->

# Operação do YWHA (PT-BR)

## Instalação e acesso

Siga os seis passos do [README](../README.md). `YWHA_DATA_DIR` e `YWHA_IMPORT_DIR` podem apontar para diretórios absolutos em discos separados. `YWHA_DOCKER_SOCKET` e `YWHA_DOCKER_GID` permitem informar a localização e o grupo do socket local. O worker no grupo Docker tem autoridade equivalente a root.

O Caddy usa certificado interno para o primeiro acesso. Compare a impressão SHA-256 exibida pelo host ou encaminhe a porta com SSH. Defina o domínio administrativo em **Ajustes** depois que seu DNS apontar para a VPS. Quando confirmar o login HTTPS nesse domínio, execute `YWHA_DISABLE_BOOTSTRAP=1 ./ywha up` para remover a publicação da porta de primeiro acesso; pode reativá-la rodando sem a variável.

## Publicar e operar projetos

1. Comprima uma amostra em ZIP, ou copie a pasta para `import/` com permissão de leitura e execução nos diretórios. O YWHA nunca altera a origem.
2. Revise as pastas e a tecnologia detectadas. O diretório público é o que contém `index.html` ou o ponto de entrada PHP. Arquivos HTML não iniciam contêiner de projeto.
3. Informe o domínio que você controla e confirme. O histórico mostra a saúde e a troca de rota. O domínio só oferece **Abrir site** depois de o certificado público e o cabeçalho da versão passarem na verificação.
4. Para atualizar, abra o detalhe, escolha **Atualizar projeto** e selecione outra origem. Para restaurar, escolha uma versão do histórico. Restaurar volta código e arquivos; não desfaz alterações em bancos de dados externos ou dados persistentes.

| Perfil | Pré-requisitos |
| --- | --- |
| HTML | `index.html`; o fallback SPA é opcional e vem desligado. |
| PHP | Código PHP ou Composer com `composer.lock` para dependências. PHP 8.4 padrão; 8.3/8.5 opcionais. Declare os diretórios que devem sobreviver a uma atualização. Scripts Composer exigem opção explícita. |
| Next.js | Next.js 14+, lock npm ou pnpm e Node 24/22. Separe variáveis de compilação das de execução. Prefira `output: standalone`. |
| Rust | `Cargo.lock`, binário e escuta em `0.0.0.0:$PORT`. Escolha o binário se houver mais de um. |
| Compose | Serviço alcançável por porta interna. Declare `x-ywha`, um rótulo `ywha.web=true` ou uma porta em `expose`. O YWHA rejeita portas publicadas, rede host, socket Docker, capacidades a mais e montagens absolutas. Publicar executa código do administrador. |

## DNS, recuperação e métricas

Preencha IPs públicos esperados em **Ajustes** e confira observações A/AAAA em **Domínios**. Se o DNS ou TLS estiver pendente, verifique os registros no provedor, abra 80/tcp e 443/tcp+udp, aguarde a propagação e escolha **Verificar novamente**. Para diagnóstico local use o log do deployment e `docker compose logs proxy worker`; códigos `diag.*` identificam as etapas em ambos os idiomas.

Métricas do host vêm de `/proc` e do volume de projetos; estatísticas de contêineres vêm do Docker. Se faltarem medidas, confira a habilitação dos controladores cgroup v2 com `docker info`. Em um host descartável para desempenho, use `scripts/measure` após cinco minutos sem atividade, durante um build e depois da limpeza.

## Backup, restauração e atualização

- `./ywha backup /caminho/backup.tar.gz` para instantâneo local. O painel e os workloads param brevemente. O snapshot pode carregar segredos; guarde com acesso restrito. Para criptografar, passe o destinatário público age ao final e use extensão `.age`.
- Restaure com `./ywha restore BACKUP [CHAVE_PRIVADA_AGE]`. Valide espaço para extrair o snapshot e guardar o estado anterior. A chave é lida de um arquivo local e não deve ficar junto do arquivo criptografado. O arquivo recupera dados locais; serviços externos e imagens de terceiros podem precisar de reconexão ou download.
- Atualize extraindo a nova versão em outra pasta, apontando para os mesmos diretórios de dados/importação e executando `./ywha update`. Ele faz backup prévio e verifica a saúde depois da reconstrução. Para retornar, use o binário compatível com o snapshot.
- Para retirar o painel sem excluir dados, use `./ywha stop`. Para parar workloads também, identifique os gerenciados com `docker ps --filter label=ywha.managed=true` e selecione os da instalação. Remover dados, imagens e volumes é uma etapa separada; confirme o backup antes de excluir manualmente.
