# Bot do Telegram / Telegram bot

[Português](#português) · [English](#english)

## Português

O bot roda dentro do painel e atende só o dono, na aba **Telegram**. O roteador só faz conexões de saída.

1. Defina um PIN em **Config.**, se ainda não houver.
2. No Telegram, abra o `@BotFather`, envie `/newbot` e copie o token.
3. Na aba **Telegram**, cole o token e toque em **Continuar**.
4. Leia o QR Code com o celular e toque em **Iniciar**. O código vale 10 minutos, e quem o usar primeiro vira o dono.

O idioma do bot é escolhido na mesma aba. Os comandos funcionam nos dois idiomas: `/sinal` e `/signal`, por exemplo.

- **Trocas de rede** (eSIM, modo, bandas) pedem confirmação e são desfeitas se a internet não voltar em 4 minutos. Quando ela volta, o bot mostra os IPs novos.
- **`/ip`** mostra o IPv4 e o IPv6 que a operadora entregou ao roteador e diz se o IPv4 é compartilhado (CGNAT).
- **Ordens com mais de 3 minutos**, enviadas com o roteador fora do ar, são ignoradas, e o bot avisa.
- **O token** fica em `telegram.json`, ao lado da configuração do painel, com permissão `0600`. A página nunca o mostra.
- **SMS:** ao chegar um, o bot só avisa. Se você quiser, ele envia a mensagem completa, com remetente, hora e texto: use `/avisos` ou a aba **Telegram**. O texto passa pelos servidores do Telegram, inclusive códigos de banco e de login. A caixa é lida uma vez por minuto.
- **Quem controla a sua conta do Telegram controla o bot.** Ative a verificação em duas etapas.

Quem usava o `nx-bot` separado, em `/data/nx-bot`, vê o botão **Importar**. O programa antigo é desligado e deixa de iniciar.

## English

The bot runs inside the panel and answers only its owner, from the **Telegram** tab. The router only makes outgoing connections.

1. Set a PIN in **Settings** if there is none.
2. In Telegram, open `@BotFather`, send `/newbot` and copy the token.
3. In the **Telegram** tab, paste the token and press **Continue**.
4. Scan the QR code with your phone and press **Start**. The code is valid for 10 minutes, and whoever uses it first becomes the owner.

The bot language is chosen in the same tab. Commands work in both languages: `/signal` and `/sinal`, for example.

- **Network changes** (eSIM, mode, bands) ask for confirmation and are undone if the internet is not back in 4 minutes. When it is back, the bot shows the new IPs.
- **`/ip`** shows the IPv4 and IPv6 the carrier gave the router and says whether the IPv4 is shared (CGNAT).
- **Orders older than 3 minutes**, sent while the router was offline, are ignored, and the bot tells you.
- **The token** is kept in `telegram.json`, next to the panel configuration, with `0600` permission. The page never shows it.
- **SMS:** when one arrives, the bot only notifies you. If you want, it sends the full message, with sender, time and text: use `/alerts` or the **Telegram** tab. The text goes through Telegram's servers, including bank and login codes. The inbox is read once a minute.
- **Whoever controls your Telegram account controls the bot.** Turn on two-step verification.

If you used the separate `nx-bot` in `/data/nx-bot`, an **Import** button appears. The old program is turned off and no longer starts.
