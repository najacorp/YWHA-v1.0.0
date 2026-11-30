<!-- coderabbit-ai-generated:v1 -->

# Contratos operacionais

Todas as operações do painel exigem sessão de administrador e proteção de origem. IDs retornados em redirecionamentos identificam recursos persistidos.

| Operação | Entrada e estado permitido | Resposta e persistência |
| --- | --- | --- |
| Receber ZIP | POST /intake/zip com uma parte archive | Valida e extrai em staging, ou responde 422. Repete com nova origem. |
| Importar | POST /intake/folder com pasta de /import listada | Copia, valida e grava o relatório. Nenhuma escrita na pasta original. |
| Revisar | GET /publish/{source} | Mostra árvore, opções de tecnologia e domínio. Não instala dependências. |
| Publicar | POST /publish/{source}; opção válida, domínio disponível ou projeto explícito sem job concorrente | Enfileira e redireciona ao deployment. Repetir o envio da mesma origem retorna o mesmo deployment. |
| Cancelar | POST /deployments/{id}/cancel; fila ou execução | Cancela na fila ou marca solicitação para o worker. Se já cancelado, retorna o mesmo deployment. |
| Repetir | POST /deployments/{id}/retry; falha ou cancelamento | Cria outro deployment com a origem preservada. Repetir a chave retorna o novo ID já criado. |
| Restaurar versão | POST /deployments/{id}/rollback; versão anterior disponível com rota ativa | Enfileira a versão anterior, pula o build, verifica e troca. Repetição com a mesma chave retorna o ID já criado. Não desfaz gravações persistentes. |
| Reverificar | POST /domains/{project}/check | Marca uma nova consulta DNS/TLS, preservando a versão. Envios repetidos mantêm a consulta pendente. |
| Eventos | GET /deployments/{id}/events | SSE retorna snapshot corrente e histórico após reconexão; reinicie a conexão para continuar acompanhamento. |
