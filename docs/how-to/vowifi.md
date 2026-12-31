# Chamadas por Wi-Fi (VoWiFi) / Wi-Fi calling

> **Não serve para emergências.** Números como 190, 192 e 193 são recusados. Tenha sempre outro telefone à mão.

## Português

A aba **VoWiFi** registra a linha do seu chip na operadora pela internet e a entrega como um ramal SIP. Você liga e atende por um aplicativo comum, como o Linphone, com o celular no Wi-Fi do roteador.

É um recurso **experimental**, sem vínculo com a operadora. Só foi testado com a Vivo.

### Usar

1. Defina um PIN em **Config.** Sem ele, a aba não deixa instalar nem ligar a linha.
2. Na aba **VoWiFi**, leia os avisos, aceite a licença e toque em **Baixar e instalar**.
3. Ative **Linha ligada**, autorize o perfil do chip e espere o estado **Registrada**.
4. Em **Conta para o telefone**, toque em **Mostrar** e copie os dados para o aplicativo SIP.
5. No aplicativo, use UDP, sem criptografia de mídia, e ponha o G.722 no topo dos codecs.

### Bom saber

- **Custo:** as chamadas saem pela sua linha, conforme o seu plano. Quem tiver a senha do ramal pode ligar.
- **SMS:** com a linha ligada, eles podem chegar só na aba VoWiFi, e não na aba Comms nem no Telegram. Evite depender disso para códigos de banco.
- **Uma chamada por vez**, e só para números brasileiros comuns: nada de 0800, 0900 ou internacional.
- **Rede:** o ramal só atende na rede de casa. A voz entre o celular e o roteador não é criptografada.
- **Tela apagada:** no Android, permita que o aplicativo rode em segundo plano. No iPhone, ele só toca enquanto estiver aberto.
- **Trocar o eSIM:** a linha dá baixa antes da troca. Um perfil novo fica parado até você autorizar; um já autorizado registra sozinho. Trocas feitas fora do painel são notadas em cerca de 30 segundos.
- **Parar ou atualizar o painel** derruba uma chamada em andamento.
- **Voz HD** depende da operadora e do telefone do outro lado.

### Ajustes e registro

- **Ajustes:** usuário, senha própria, porta, DDD e duração máxima das chamadas. Salvar reinicia a linha.
- **Chamadas:** duração, codec, pacotes perdidos e quem encerrou. Os números não são guardados.
- **Registro:** o que aconteceu com a linha, os telefones, os SMS e o chip, com filtro, detalhes técnicos e botão para baixar. Fica só na memória e recomeça com o painel.
- **O telefone não conecta?** Veja o filtro **Telefones**: senha errada aparece ali. Se nada aparecer, o celular não está chegando ao roteador.

### VoLTE do modem e telefone analógico

O modem tem o próprio IMS (VoLTE), que atende o telefone ligado na porta analógica. Se ele e o VoWiFi estiverem registrados, a operadora pode dividir chamadas e SMS entre os dois.

A opção **Desligar o VoLTE do modem com a linha registrada** evita isso, mas **o telefone analógico pode parar, inclusive para o 190**. Ela vem desligada. O painel religa o VoLTE quando a linha é desligada, fica 10 minutos fora ou o painel é encerrado; se você já o usava desligado, nada muda. Depois de uma falta de energia, o painel precisa abrir de novo para religá-lo.

### Remover

Toque em **Remover**. Os programas são apagados; os SMS recebidos só saem se você marcar a opção.

## English

> **Not for emergencies.** Numbers such as 190, 192 and 193 are refused. Always keep another phone at hand.

The **VoWiFi** tab registers your SIM's line with the carrier over the internet and offers it as a SIP extension. You make and answer calls from an ordinary app such as Linphone, with the phone on the router's Wi-Fi.

It is **experimental** and not affiliated with the carrier. It has only been tested with Vivo, in Brazil.

### Using it

1. Set a PIN in **Settings**. Without one, the tab will not install the component or turn the line on.
2. In the **VoWiFi** tab, read the notices, accept the license and tap **Download and install**.
3. Turn **Line on**, allow the SIM profile and wait for the **Registered** state.
4. In **Phone account**, tap **Show** and copy the details into the SIP app.
5. In the app, use UDP, no media encryption, and put G.722 first in the codec list.

### Good to know

- **Cost:** calls go through your line, according to your plan. Anyone with the extension password can call.
- **SMS:** while the line is on, messages may arrive only in the VoWiFi tab, not in the Comms tab or on Telegram. Do not rely on it for bank codes.
- **One call at a time**, and only to ordinary Brazilian numbers: no toll-free, premium or international numbers.
- **Network:** the extension only works on the home network. Voice between the phone and the router is not encrypted.
- **Screen off:** on Android, let the app run in the background. On iPhone, it rings only while open.
- **Switching eSIM profiles:** the line signs off before the switch. A new profile stays off until you allow it; an allowed one registers by itself. Switches made outside the panel are noticed in about 30 seconds.
- **Stopping or updating the panel** drops an ongoing call.
- **HD voice** depends on the carrier and on the other phone.

### Settings and log

- **Settings:** user, your own password, port, area code and longest call. Saving restarts the line.
- **Calls:** duration, codec, lost packets and who ended them. Numbers are not stored.
- **Log:** what happened to the line, phones, SMS and SIM, with filters, technical details and a download button. It stays in memory only and starts over with the panel.
- **Phone will not connect?** Check the **Phones** filter: a wrong password shows up there. If nothing does, the phone is not reaching the router.

### Modem VoLTE and the analog phone

The modem has its own IMS (VoLTE), which serves the phone plugged into the analog port. If both it and VoWiFi are registered, the carrier may split calls and SMS between them.

The option **Turn off the modem's VoLTE while the line is registered** avoids that, but **the analog phone may stop working, including for emergency calls**. It is off by default. The panel turns VoLTE back on when the line is turned off, has been down for 10 minutes, or the panel is stopped; if you already kept it off, nothing changes. After a power cut, the panel must be running again to turn it back on.

### Removing it

Tap **Remove**. The programs are deleted; received SMS go too only if you tick the option.
