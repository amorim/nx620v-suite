# Sua linha no celular: VoLTE e VoWiFi / Your line on a phone: VoLTE and VoWiFi

> **Não serve para emergências.** Números como 190, 192 e 193 são recusados. Tenha sempre outro telefone à mão.

## Português

A aba **Telefone** registra a linha do seu chip na operadora, por VoLTE ou VoWiFi, e a entrega como um ramal SIP. Você liga e atende por um aplicativo comum, como o Linphone, com o celular no Wi-Fi do roteador.

É um recurso **experimental**, sem vínculo com a operadora. Foi testado em poucas redes do Brasil.

### Usar

1. Defina um PIN em **Config.** Sem ele, a aba não deixa instalar nem ligar a linha.
2. Na aba **Telefone**, leia os avisos, aceite a licença e toque em **Baixar e instalar**. Vêm o ramal e o VoLTE; o VoWiFi é opcional e instalado à parte.
3. Ative **Linha ligada**, autorize o perfil do chip e espere o estado **Registrada**.
4. Em **Conta para o telefone**, toque em **Mostrar** e copie os dados para o aplicativo SIP.
5. No aplicativo, use UDP, sem criptografia de mídia, e ponha o G.722 no topo dos codecs.

### Bom saber

- **Custo:** as chamadas saem pela sua linha, conforme o seu plano. Quem tiver a senha do ramal pode ligar.
- **SMS:** no VoLTE, ficam com o modem. No VoWiFi, podem chegar por ele. A aba **Comms** e o bot do Telegram mostram os dois caminhos juntos.
- **Uma chamada por vez**, e só para números brasileiros comuns: nada de 0800 ou 0900. Ligações internacionais são opcionais; veja **Ajustes**.
- **Rede:** o ramal só atende na rede de casa. A voz entre o celular e o roteador não é criptografada.
- **Tela apagada:** no Android, permita que o aplicativo rode em segundo plano. No iPhone, ele só toca enquanto estiver aberto.
- **Trocar o eSIM:** a linha dá baixa antes da troca. Um perfil novo fica parado até você autorizar; um já autorizado registra sozinho. Trocas feitas fora do painel são notadas em cerca de 30 segundos.
- **Chip comum** funciona igual ao eSIM. Antes de tirá-lo, desative **Linha ligada**, para a linha dar baixa. Se ele sair sem isso, o painel dá baixa em cerca de 1 minuto e meio.
- **Parar ou atualizar o painel** derruba uma chamada em andamento.
- **Voz HD** depende da operadora e do telefone do outro lado.

### Ajustes e registro

- **Ajustes:** usuário, senha própria, porta, DDD e duração máxima das chamadas. Salvar reinicia a linha.
- **Ligações internacionais:** vêm desligadas, porque podem custar caro e qualquer um com a senha do ramal poderia fazê-las. Ligue a opção em **Ajustes** e disque com `+` e o código do país, como `+351`. Satélite, números premium e serviços especiais continuam bloqueados. Exige o componente 0.2.2 e nunca foi testado em uma operadora.
- **Chamadas:** duração, codec, pacotes perdidos e quem encerrou. Os números não são guardados.
- **Registro:** o que aconteceu com a linha, os telefones, os SMS e o chip, com filtro, detalhes técnicos e botão para baixar. Fica só na memória e recomeça com o painel.
- **O telefone não conecta?** Veja o filtro **Telefones**: senha errada aparece ali. Se nada aparecer, o celular não está chegando ao roteador.

### VoLTE ou VoWiFi

**O VoLTE é o recomendado**, e o VoWiFi é a reserva, para quando o modem não registrar ou faltar sinal. Para tê-lo, toque em **Instalar o VoWiFi** e depois escolha-o em **Caminho das chamadas**. O aplicativo do celular não muda: mesmo servidor, usuário e senha.

| | VoLTE (recomendado) | VoWiFi (reserva) |
|---|---|---|
| Caminho | rede móvel, pelo próprio modem | internet, por um túnel com a operadora |
| Precisa de | sinal, e a operadora aceitar o modem | internet, e a operadora oferecer VoWiFi à linha |
| SMS | ficam com o modem | recebe e envia |
| Instalação | vem com o ramal | opcional, à parte |

- **Só um por vez**, para a operadora não dividir as chamadas.
- **No VoLTE**, o painel liga o IMS do modem enquanto a linha estiver ativa e depois o devolve ao que era. Se faltar energia, ele faz isso quando abrir de novo.
- **Ajustes gravados no modem:** desde o componente 0.2.2, a linha por VoLTE corrige os ajustes de IMS que impedem o registro em algumas operadoras. Eles **continuam gravados** depois de desligar a linha. Quando algum muda, a internet cai por alguns segundos.
- **Um telefone na porta analógica** pode tocar junto no VoLTE.
- **Estado do VoLTE:** chamadas funcionaram com um telefone Android na Vivo e na rede 724-77. Na 724-02, uma chamada feita pelo Android funcionou com o componente 0.2.2; receber ainda não foi testado. O projeto dos programas também relata chamadas na 724-03 e na 724-10. Uso por várias horas ainda não foi testado.
- **Estado do VoWiFi:** funcionou na Vivo; a rede 724-77 recusou a linha.
- **A troca não é automática:** se um caminho falhar, escolha o outro.

### VoLTE do modem e telefone analógico

Esta parte vale para a linha por **VoWiFi**.


O modem tem o próprio IMS (VoLTE), que atende o telefone ligado na porta analógica. Se ele e o VoWiFi estiverem registrados, a operadora pode dividir chamadas e SMS entre os dois.

A opção **Desligar o VoLTE do modem com a linha registrada** evita isso, mas **o telefone analógico pode parar, inclusive para o 190**. Ela vem desligada. O painel religa o VoLTE quando a linha é desligada, fica 10 minutos fora ou o painel é encerrado; se você já o usava desligado, nada muda. Depois de uma falta de energia, o painel precisa abrir de novo para religá-lo.

### SMS

A aba **Comms** junta os SMS do modem e do VoWiFi e mostra por onde cada um chegou. A mesma mensagem recebida pelos dois aparece uma vez. Se um lado falhar, o outro continua aparecendo.

Para enviar, escolha o caminho:

- **Automático:** usa o VoWiFi se a linha estiver registrada por ele e o destino for um celular do Brasil. Se não der, e nada tiver saído, usa o modem.
- **Modem** ou **VoWiFi:** usa só o caminho escolhido.

A operadora pode aceitar um SMS e recusá-lo segundos depois. A caixa de saída mostra **Entregue** ou **Não entregue** quando esse aviso chega. Depois de uma recusa, o automático usa o modem até um SMS por VoWiFi ser entregue.

Se a operadora não confirmar um envio por VoWiFi, o painel avisa e **não reenvia sozinho**, para não duplicar a mensagem nem a cobrança. Até o próximo envio confirmado, ou até a linha reiniciar, o automático usa o modem.

### Remover

**Remover o VoWiFi** apaga só a reserva; escolha o VoLTE antes. **Remover**, no fim da página, desliga a linha e apaga tudo; os SMS recebidos só saem se você marcar a opção.

## English

> **Not for emergencies.** Numbers such as 190, 192 and 193 are refused. Always keep another phone at hand.

The **Phone** tab registers your SIM's line with the carrier, over VoLTE or VoWiFi, and offers it as a SIP extension. You make and answer calls from an ordinary app such as Linphone, with the phone on the router's Wi-Fi.

It is **experimental** and not affiliated with the carrier. It has been tested on few networks, in Brazil.

### Using it

1. Set a PIN in **Settings**. Without one, the tab will not install the component or turn the line on.
2. In the **Phone** tab, read the notices, accept the license and tap **Download and install**. It brings the extension and VoLTE; VoWiFi is optional and installed separately.
3. Turn **Line on**, allow the SIM profile and wait for the **Registered** state.
4. In **Phone account**, tap **Show** and copy the details into the SIP app.
5. In the app, use UDP, no media encryption, and put G.722 first in the codec list.

### Good to know

- **Cost:** calls go through your line, according to your plan. Anyone with the extension password can call.
- **SMS:** with VoLTE, they stay with the modem. With VoWiFi, they may arrive over it. The **Comms** tab and the Telegram bot show both paths together.
- **One call at a time**, and only to ordinary Brazilian numbers: no toll-free or premium numbers. International calls are optional; see **Settings**.
- **Network:** the extension only works on the home network. Voice between the phone and the router is not encrypted.
- **Screen off:** on Android, let the app run in the background. On iPhone, it rings only while open.
- **Switching eSIM profiles:** the line signs off before the switch. A new profile stays off until you allow it; an allowed one registers by itself. Switches made outside the panel are noticed in about 30 seconds.
- **An ordinary SIM** works like an eSIM. Turn **Line on** off before removing it, so the line signs off. Otherwise, the panel signs it off in about a minute and a half.
- **Stopping or updating the panel** drops an ongoing call.
- **HD voice** depends on the carrier and on the other phone.

### Settings and log

- **Settings:** user, your own password, port, area code and longest call. Saving restarts the line.
- **International calls:** off by default, because they can be expensive and anyone with the extension password could make them. Turn the option on in **Settings** and dial with `+` and the country code, such as `+351`. Satellite, premium and special-service numbers stay blocked. It needs component 0.2.2 and was never tested on a carrier.
- **Calls:** duration, codec, lost packets and who ended them. Numbers are not stored.
- **Log:** what happened to the line, phones, SMS and SIM, with filters, technical details and a download button. It stays in memory only and starts over with the panel.
- **Phone will not connect?** Check the **Phones** filter: a wrong password shows up there. If nothing does, the phone is not reaching the router.

### VoLTE or VoWiFi

**VoLTE is the recommended path**, and VoWiFi is the backup, for when the modem does not register or there is no signal. To have it, tap **Install VoWiFi** and then choose it under **Path for the calls**. The phone app stays the same: same server, user and password.

| | VoLTE (recommended) | VoWiFi (backup) |
|---|---|---|
| Path | mobile network, through the modem itself | internet, through a tunnel to the carrier |
| Needs | signal, and a carrier that accepts the modem | internet, and a carrier that offers VoWiFi for the line |
| SMS | stay with the modem | receives and sends |
| Installation | comes with the extension | optional, separate |

- **Only one at a time**, so the carrier does not split the calls.
- **With VoLTE**, the panel turns the modem's IMS on while the line is active and then puts it back. After a power cut, it does so when it runs again.
- **Settings saved in the modem:** since component 0.2.2, the VoLTE line corrects the IMS settings that block registration on some carriers. They **stay saved** after the line is turned off. When one changes, the internet drops for some seconds.
- **A phone on the analog port** may ring too with VoLTE.
- **State of VoLTE:** calls worked with an Android phone on Vivo and on network 724-77. On 724-02, a call made from the Android phone worked with component 0.2.2; receiving one was not tested. The programs' project also reports calls on 724-03 and 724-10. Use for several hours has not been tested.
- **State of VoWiFi:** it worked on Vivo; network 724-77 refused the line.
- **There is no automatic switch:** if one path fails, choose the other.

### Modem VoLTE and the analog phone

This part applies to the **VoWiFi** line.


The modem has its own IMS (VoLTE), which serves the phone plugged into the analog port. If both it and VoWiFi are registered, the carrier may split calls and SMS between them.

The option **Turn off the modem's VoLTE while the line is registered** avoids that, but **the analog phone may stop working, including for emergency calls**. It is off by default. The panel turns VoLTE back on when the line is turned off, has been down for 10 minutes, or the panel is stopped; if you already kept it off, nothing changes. After a power cut, the panel must be running again to turn it back on.

### SMS

The **Comms** tab joins the modem and VoWiFi SMS and shows how each one arrived. The same message received through both appears once. If one side fails, the other still shows.

To send, choose the path:

- **Automatic:** uses VoWiFi if the line is registered over it and the number is a Brazilian mobile. If that is not possible, and nothing went out, it uses the modem.
- **Modem** or **VoWiFi:** uses only the chosen path.

The carrier may accept an SMS and refuse it seconds later. The outbox shows **Delivered** or **Not delivered** when that report arrives. After a refusal, automatic uses the modem until an SMS over VoWiFi is delivered.

If the carrier does not confirm an SMS over VoWiFi, the panel tells you and **does not send it again by itself**, to avoid a duplicate message or charge. Until the next confirmed one, or until the line restarts, automatic uses the modem.

### Removing it

**Remove VoWiFi** deletes only the backup; choose VoLTE first. **Remove**, at the end of the page, turns the line off and deletes everything; received SMS go too only if you tick the option.
