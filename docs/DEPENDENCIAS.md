<!-- coderabbit-ai-generated:v1 -->

# Dependências

As dependências do painel são fixadas por checksum em go.sum; a implementação mantém Go puro com CGO desligado. As imagens usadas para construir e operar estão registradas em build/images.lock.

BurntSushi/toml é o decodificador de catálogos do go-i18n e de manifestos Cargo. go.yaml.in/yaml/v3 analisa o manifesto Compose para rejeitar campos antes de resolver o modelo pelo compose-go. O alvo principal não requer Node.js, npm ou Playwright na VPS; essas ferramentas são para testes de desenvolvimento e para projetos Next.js publicados em contêiner.

O utilitário de instalação usa Bash, Python 3 (leitura da saída JSON do Compose), OpenSSL, utilitários GNU, curl, unzip e Docker com Compose e Buildx. Quando necessário, sudo cria diretórios com a propriedade explícita dos serviços.
