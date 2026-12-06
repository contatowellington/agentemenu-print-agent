# AgenteMenu — Assistente de Impressão (Windows)

Programa oficial do **AgenteMenu** (serviço do Grupo GustaMenu) para o computador
do balcão: imprime os pedidos na impressora térmica e avisa a loja quando chega
pedido. Escrito em **Go**: um único `.exe`, sem nada para instalar antes.

## O que aparece na tela

- **Barra compacta (300×56)** no canto da tela, sempre visível e sem roubar o
  foco de quem está digitando. Mostra pedidos e vendas de hoje; fica
  **amarela** com pedido novo, **verde** com pagamento confirmado e **pisca**
  enquanto o alarme toca. A bolinha mostra a saúde: verde (ok), vermelha
  (internet, código ou impressora com problema), cinza (falta configurar).
- **Painel lateral (380 px)**, ao clicar na barra: aviso do pedido novo com
  **Silenciar**, resumo do dia (pedidos, vendido, para aceitar), lista dos
  pedidos de hoje (hora, número, primeiro nome, entrega/retirada e bairro,
  valor, pagamento, etapa, situação da impressão) com **Reimprimir**, impressora
  em uso, **Abrir painel da loja** e **Imprimir teste**.
- Ícone da Dora perto do relógio, com o menu completo.

Privacidade: o painel recebe só o **primeiro nome** e o **bairro** do cliente.

## Instalação e atualização

1. Baixe `AgenteMenu-PrintAgent-vX.Y.Z.exe` no painel da loja (Impressão).
2. Na primeira vez o Windows pode mostrar "O Windows protegeu o computador":
   **Mais informações → Executar assim mesmo** (o arquivo não é assinado).
3. O assistente se copia para `%LOCALAPPDATA%\AgenteMenu\PrintAgent`, cria o
   atalho no menu Iniciar, entra em "Aplicativos instalados" e abre com o
   Windows. Não pede administrador.
4. Cole o código gerado no painel da loja e escolha a impressora.

Versões novas chegam sozinhas: o servidor informa a versão publicada
(`api/print_agent_release.json`), o assistente baixa do GitHub, **confere o
SHA-256** e troca o próprio `.exe`. Quem vem da versão GustaMenu 1.6 tem a
configuração migrada automaticamente (código, impressora e endereço novo
`agentemenu.com.br`); a 1.6 é fechada e sai do início do Windows.

## Build

```
build.bat
```

Requer Go 1.21+. Gera `AgenteMenu.PrintAgent.exe` e mostra o SHA-256, que vai
no `print_agent_release.json` do servidor junto com a URL da release.

Teste local sem instalar nada: `AGENTEMENU_DEV=1` e `AGENTEMENU_CONFIG_DIR`
apontando para uma pasta com `settings.json` de teste.
