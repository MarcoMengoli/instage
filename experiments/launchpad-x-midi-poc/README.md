# Launchpad X MIDI Lab · DO NOT MERGE

Banco prova monouso per la [issue #22](https://github.com/MarcoMengoli/instage/issues/22). Il solo dispositivo controllato è la superficie MIDI selezionata. Gli otto fari della demo sono valori in memoria.

## Avvio

Servono Go **1.24.2 o successivo**, CGO attivo e compilatori C/C++. Su macOS ARM64 usare i Command Line Tools di Xcode (`xcode-select --install`). Su Raspberry Pi OS **64-bit** installare `build-essential libasound2-dev` e una toolchain Go ARM64 della versione richiesta. Compilare direttamente su ciascun host.

```sh
cd experiments/launchpad-x-midi-poc
go test ./...
go run .
```

Aprire **http://127.0.0.1:8787**. Per un Pi senza desktop usare `ssh -L 8787:127.0.0.1:8787 utente@raspberrypi` e aprire lo stesso indirizzo sul Mac. Il modulo usa gomidi **v2.3.24** (MIT) e il binding RtMidi **6.0.0** incluso in `rtmididrv` (licenza permissiva MIT). Usa CoreMIDI su macOS e il sequencer ALSA su Linux. La coda nativa raccoglie gli input mentre Go serve la pagina. [Modulo e sorgenti del driver](https://pkg.go.dev/gitlab.com/gomidi/midi/v2@v2.3.24/drivers/rtmididrv/imported/rtmidi)

## Collegamento e recupero

1. Collegare il controller, scegliere **Refresh ports**, quindi scegliere esplicitamente **LPX MIDI** sia in IN sia in OUT. LPX DAW serve alla Session delle DAW. Su ALSA, se i nomi sono ambigui, confrontarli con `aconnect -l` (pacchetto `alsa-utils`).
2. **Connect** interroga il modo precedente con SysEx `0E`. **Programmer** invia `0E 01` e riallinea l'intera superficie. **Read mode** permette di confrontare lo stato richiesto con la risposta IN. Per leggere il firmware inviare il Device Inquiry precompilato e annotare i quattro byte di versione.
3. **Disconnect** o **Ctrl-C** ripristina il modo precedente se conosciuto, altrimenti Live, quando il banco ha cambiato modo. Dopo un'interruzione USB o un crash, ricollegare, aggiornare le porte, selezionarle di nuovo e premere **Live**. Il comando di recupero è `F0 00 20 29 02 0C 0E 00 F7` su LPX MIDI OUT. Se si vuole restare in Live anche dopo Disconnect e il modo iniziale era Programmer, chiudere il banco e inviare questo comando da un monitor MIDI. La selezione via SysEx può bloccare l'accesso a Setup dal tasto Session. [Protocollo MIDI e ripristino](https://userguides.novationmusic.com/hc/en-gb/articles/24001489325330-MIDI-on-Launchpad-X)

## Prove al banco

- Con la simulazione disattivata, selezionare un pad sullo schermo e usare **Set selected LED**. Confrontare gli angoli 11/18 in basso e 81/88 in alto, i tasti 91–98 in alto, 19–89 a destra e il LED logo 99. I 64 pad inviano note e i 16 tasti inviano CC. Confrontare l'orientamento **sul dispositivo** con il [diagramma Programmer di Novation](https://userguides.novationmusic.com/hc/en-gb/articles/24001475492498-Controlling-the-Launchpad-X-surface).
- Per RGB provare nero, rosso, verde, blu, bianco, un misto e livelli intermedi. La pagina mostra i tre valori trasmessi, arrotondati da 0–255 a 0–127. Per la palette scegliere indici 0–127. Flash alterna A e B, Pulse usa A. All color / All off coprono 81 LED in un SysEx `03` oppure con invii individuali. Sweep riempie la griglia, Chase sposta un LED. Confrontare messaggi/s, durata dell'ultimo invio al driver ed errori.
- Osservare il colore prima, durante e dopo pressione, aftertouch e rilascio, anche con due pad premuti. **Read LED feedback** legge `0A` (interno/esterno). La guida descrive la scrittura come impostazione di Setup e non garantisce che sia temporanea. Il banco esegue soltanto la lettura. Ripetere con **Reapply requested LED** e annotare eventuali sfarfallii. Il monitor distingue raw IN e OUT, conserva gli ultimi 160 eventi e abbrevia a 512 byte i pacchetti lunghi. Gli invii manuali accettano note, CC, inquiry, query modo/feedback e SysEx LED validati. [Impostazioni del feedback](https://userguides.novationmusic.com/hc/en-gb/articles/24001463447826-Launchpad-X-configuration-messages)
- Per confrontare i tempi, impostare il BPM nella simulazione, tornare al banco e provare Flash/Pulse prima senza clock, poi con **Send MIDI clock** (24 impulsi per quarto). Il LED Tap della simulazione segue il timer software. Annotare al banco sincronismo, flicker e ritardo visibile.

## Simulazione

Attivare **Virtual lights simulation**. Usare i pad via MIDI o tenendoli premuti sulla pagina, anche con controller scollegato. La numerazione delle righe parte **dall'alto**. Il mapping dimostrativo è in `surface.go`.

| Indirizzi | Funzione |
|---|---|
| 81–88 | Palette RGB. Il colore selezionato ha intensità piena e si applica al gruppo selezionato se acceso. |
| 71–78 | Selezione di uno degli otto gruppi virtuali, ciascuno con un faro. |
| 61–68 / 51–58 | Hold / Toggle sullo stesso faro per colonna. Hold disarma Toggle. Il rilascio spegne solo quel faro. |
| 41–48, 31–38, 21–28 | 24 preset dimostrativi. La scena selezionata pulsa. |
| 11–18 | Speed ×⅛, ×¼, ×½, ×1, ×2, ×4, ×8, ×16 per Sweep e Chase. |
| 91 / 92 / 93 / 94 | Manual / Auto / All off / Tap. Auto azzera gli interventi manuali. Tap media gli ultimi quattro intervalli e ricomincia dopo una pausa di oltre 3 s. |

Il bordo ciano mostra il pad premuto, il riempimento mostra il LED richiesto, la riga *lamps* mostra gli otto output virtuali. Dopo una riconnessione gli stati stabili vengono riallineati in Programmer, mentre gli Hold vengono rilasciati.

Il resoconto delle prove software e la tabella per registrare i collaudi fisici su Mac e Pi sono nella [issue #22](https://github.com/MarcoMengoli/instage/issues/22).
