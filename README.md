<!-- coderabbit-ai-generated:v1 -->

# YWHA · Painel web para uma VPS

O YWHA publica projetos numa VPS Linux e acompanha as versões e o estado do servidor. Uma instalação tem uma conta de administração. Interface em português do Brasil e inglês.

[English](docs/OPERATIONS.en.md) · [Operação em português](docs/OPERACAO.pt-BR.md) · [Progresso e ensaios](PROGRESS.md)

## Instalação em seis passos

1. Extraia o ZIP em um diretório de trabalho. Alvo: Ubuntu Server 24.04 LTS, Docker Engine 27+, Compose 2.29+, Buildx, cgroup v2, Bash, Python 3, OpenSSL, `curl`, `unzip` e `sudo` se necessário. Referência: 2 vCPU, 2 GiB de RAM, 2 GiB de swap e SSD de 40 GB.
2. Execute `cp .env.example .env`. Por padrão, o painel responde na interface local na porta 8443. Para sites públicos, libere 80/tcp e 443/tcp+udp. Para acesso à interface local em outra máquina, use `ssh -L 8443:127.0.0.1:8443 OPERADOR@VPS`.
3. Execute `./ywha up`. O utilitário cria os diretórios de estado e importação, constrói as imagens e aguarda a saúde da instalação.
4. Execute `./ywha claim-token` no host e mantenha o token privado.
5. Abra `https://localhost:8443` pelo túnel ou use o endereço que configurou. Confira o certificado interno com `./ywha cert-fingerprint localhost` (ou passe o hostname configurado no lugar de `localhost`).
6. Escolha o idioma, informe o token, o usuário e uma senha com pelo menos 12 caracteres. Para recuperar o acesso posteriormente, use `./ywha reset-password` no host.

## Primeiro site

No painel, vá até **Publicar projeto**. Envie um ZIP ou coloque uma cópia da pasta em `import/`, com permissões de leitura para o serviço. Selecione o perfil, o diretório público e um domínio sob seu controle. Aponte o registro A e, se usado, o AAAA para a VPS. Use **Domínios** para consultar DNS, versão atendida e certificado. A amostra `samples/faro-meridiano` tem três páginas com assets relativos.

O worker é executado como usuário não-root com acesso ao socket do Docker. **Esse acesso equivale a root no host.** O web e o proxy não montam o socket. Docker Compose é código do administrador: a validação reduz erros de configuração, mas não é uma fronteira de segurança.

## Operação

- `./ywha backup ARQUIVO [DESTINATÁRIO_AGE]` e `./ywha restore ARQUIVO [ARQUIVO_DE_CHAVE_AGE]`.
- `./ywha update [BACKUP_PRÉVIO]`. Para atualizar a partir de outra versão, aponte para as mesmas pastas de dados e importação.
- `./ywha stop` para parar o painel sem apagar dados. Os workloads publicados precisam ser parados separadamente; veja o guia.
- Consulte [desvios conhecidos](docs/DESVIOS.md) e [versões](docs/VERSOES.md) antes de usar em produção.

Licença Apache-2.0. Consulte NOTICE e THIRD_PARTY_LICENSES.
