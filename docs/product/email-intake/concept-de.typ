// German concept for the product owner: reporting tickets by e-mail. Nothing here is built.
// Build: typst compile concept-de.typ
#set page(paper: "a4", flipped: true, margin: (x: 16mm, y: 14mm), numbering: "1 / 1", footer-descent: 6mm)
#set text(font: "Helvetica Neue", size: 11pt, lang: "de")
#set par(leading: 0.62em)
#show heading.where(level: 1): it => block(below: 9pt, text(19pt, weight: "bold", it.body))
#show heading.where(level: 2): it => block(above: 11pt, below: 6pt, text(12.5pt, weight: "bold", it.body))
#set table(stroke: 0.5pt + luma(200), inset: 6pt)

#let check(body) = block(fill: rgb("#e8f2ec"), inset: 8pt, radius: 4pt, width: 100%)[*Hier prüfen:* #body]
#let shot(path, height: 138mm) = align(center, box(stroke: 0.6pt + luma(190), radius: 3pt, clip: true, image(path, height: height)))

= Tickets per E-Mail melden
Konzept für Turaco, Stand 25.12.2026. *Noch nichts gebaut*; die Bilder zeigen die heutige Oberfläche mit eingezeichnetem Vorschlag und Beispieldaten.

*Wozu:* Heute kann man eine Störung nur angemeldet in Turaco melden. Wer nicht hineinkommt oder der IT lieber mailt, fehlt im System, und die IT tippt nach. Künftig holt Turaco ein IT-Postfach ab: Aus der Mail einer bekannten Person wird ein Ticket, ihre Antworten hängen sich daran.

== So läuft es
#table(columns: (8mm, 1fr, 1.45fr),
  [*1*], [Anna mailt an it-hilfe\@klinik.example], [Betreff wird Titel, Text wird Beschreibung, Anhänge hängen am Ticket.],
  [*2*], [Turaco prüft den Absender], [Die Adresse gehört zu einem aktiven Konto *und* der Mailserver bestätigt, dass die Mail echt ist.],
  [*3*], [Ticket entsteht], [Anna ist „Gemeldet von“. Die vorhandenen Routing-Regeln wählen die Warteschlange. Anna bekommt eine Bestätigung mit Ticketnummer.],
  [*4*], [IT antwortet in Turaco wie immer], [Anna bekommt die Antwort per Mail und antwortet einfach auf diese Mail.],
  [*5*], [Alles andere], [Wartet unter „E-Mail zur Prüfung“; die IT wird benachrichtigt und entscheidet.],
)

== Was du entscheiden sollst (Seite 10)
*1.* Bauen wir das? #h(6mm) *2.* Was passiert mit unbekannten Absendern? #h(6mm) *3.* Steht die Antwort der IT in der Mail?

== Ehrliche Grenze
Wer nicht in Windows hineinkommt, kommt oft auch nicht an sein Firmenpostfach. Es hilft dann die Mail vom Handy. Kommt sie von einer privaten Adresse, landet sie in der Prüfung; die IT ordnet sie der Person zu und kann die Antworten auch dorthin schicken (Seite 7). Ohne jedes Mailgerät bleibt nur das Telefon.

#pagebreak()
= Einrichtung: Administration › Tickets per E-Mail
#check[Reichen diese Angaben und Regeln, oder fehlt dir eine Einstellung? Postfach und Regeln werden getrennt gespeichert. Ausgeschaltet ist es, bis jemand hier einschaltet.]
#shot("images/setup.png")

#pagebreak()
= Wenn die Verbindung nicht klappt
#check[Versteht man, was los ist und was zu tun ist? Hier mit der Anmeldung „Benutzer und Passwort“. Dieselbe Meldung erscheint bei „Verbindung prüfen“.]
#shot("images/connection-failed.png", height: 135mm)

#pagebreak()
= Ein Ticket aus einer Mail
#check[Sieht die IT sofort, dass es per Mail kam („Per E-Mail gemeldet“, „Antwort per E-Mail“) und wohin ihre Antwort geht (Hinweis unter dem Textfeld)?]
#grid(columns: (1fr, 1fr), gutter: 6mm, align: top,
  [#align(center)[Oben: woher das Ticket kommt] #shot("images/ticket.png", height: 130mm)],
  [#align(center)[Weiter unten: Antwort per Mail und Rückweg] #shot("images/ticket-reply.png", height: 116mm)],
)

#pagebreak()
= Anhänge und Handy
#grid(columns: (1fr, 0.8fr), gutter: 10mm,
  [
    #check[Das Foto aus der Mail liegt im vorhandenen Kasten „Anhänge“ am Ticket, nach der Virenprüfung.]
    #shot("images/ticket-attachments.png", height: 112mm)
    Übernommen wird, was auch beim Hochladen erlaubt ist (ab Werk Bilder, PDF, Office und Text, bis 25 MB je Datei; ZIP nur, wenn die IT es eigens freigibt). Anderes wird weggelassen; das Ticket nennt den Dateinamen. Kleine Logos aus Signaturen werden übersprungen. Ohne eingerichteten Dateispeicher mit Virenscanner werden keine Anhänge übernommen, und das Ticket sagt es.
  ],
  [
    #check[Dasselbe Ticket am Handy, dunkle Darstellung.]
    #shot("images/ticket-phone-dark.png", height: 138mm)
  ],
)

#pagebreak()
= Was nicht von selbst ein Ticket wird: „E-Mail zur Prüfung“
#check[Sind die drei Knöpfe das, was die IT braucht? Bei „Echtheit nicht bestätigt“ ist bewusst kein Knopf hervorgehoben. „Verwerfen“ fragt vorher nach.]
#shot("images/held.png", height: 112mm)
*So erfährt die IT davon:* Alle, die alle Tickets bearbeiten dürfen, bekommen eine Benachrichtigung in Turaco, sobald eine Mail wartet (mehrere kurz nacheinander gebündelt), und eine Erinnerung drei Tage vor dem Löschen. Am Menüpunkt steht die Zahl, an jeder Mail die restliche Zeit. Nach 14 Tagen löscht Turaco die Mail; im Postfach liegt sie noch im Ordner „Turaco/Erledigt“, solange die IT ihn aufbewahrt.

#pagebreak()
= Wenn jemand von einer privaten Adresse schreibt
#check[Ist das der richtige Weg für Peter, der nicht an sein Firmenpostfach kommt? Der Haken ist aus, bis jemand aus der IT ihn bewusst setzt.]
#grid(columns: (1fr, 0.82fr), gutter: 8mm, align: top,
  [#align(center)[„Als Ticket anlegen“] #shot("images/dialog-create.png", height: 86mm)],
  [#align(center)[Im Ticket: wohin die Antwort geht] #shot("images/ticket-private-reply.png", height: 100mm)],
)
- *Mit Haken:* Ticketnummer und Antworten gehen an die Firmenadresse *und* an die private. *Ohne Haken:* nur an die Firmenadresse; die IT ruft an.
- *Folgemails von privat* hängen sich an genau dieses Ticket, wenn sie darauf antworten (oder die Nummer nennen) und der Mailanbieter ihre Echtheit bestätigt. Sonst, und bei jedem neuen Anliegen: wieder Prüfung. Die private Adresse wird nicht mit dem Konto verknüpft.
- *Datenschutz:* Antworttexte liegen dann bei einem fremden Mailanbieter, also nichts Vertrauliches und keine Patientendaten hineinschreiben. Die Adresse steht nur an diesem Ticket, lässt sich dort entfernen und wird beim Schließen gelöscht.

#pagebreak()
= Die schwierigen Fälle
#table(columns: (50mm, 1fr),
  [*Fall*], [*Was Turaco tut*],
  [Unbekannter Absender], [Kommt in die Prüfung, die IT wird benachrichtigt, *keine* automatische Antwort (sonst antwortet Turaco auch Werbung und Betrügern). Externe Dienstleister-Konten legen auch heute keine Tickets an; ihre Mails landen ebenfalls dort.],
  [Gefälschter Absender], [Eine Absenderzeile kann jeder hinschreiben. Von selbst verarbeitet wird nur, was der eigene Mailserver als echt markiert hat. Sonst Prüfung. Eine Mail kann nie mehr als „melden“ und „antworten“: keine Priorität, kein Status, kein Passwort, keine Befehle.],
  [Antwort zum Ticket], [Erkannt an der Mail, auf die geantwortet wird, oder an der Ticketnummer im Betreff. Angehängt nur, wenn die Person selbst am Ticket beteiligt ist; die Nummer allein genügt nicht.],
  [IT-Mitarbeiter antwortet per Mail], [Wird *interne Notiz*, nie eine Antwort an die meldende Person. So rutscht nichts Internes nach außen.],
  [Ticket wartet / gelöst / geschlossen], [Wartet es auf die Person, läuft es weiter. Ist es gelöst, wird die Antwort angehängt und die IT benachrichtigt; neu geöffnet wird nur per Knopf. Geschlossene nehmen nichts mehr an: Prüfung.],
  [Abwesenheitsnotiz, Unzustellbar-Meldung, Verteiler, Rundbrief], [Werden an ihren Kennzeichen erkannt, gezählt und verworfen. Nie ein Ticket, nie eine Antwort.],
  [Mail-Schleife], [Turaco kennzeichnet eigene Mails als automatisch, verarbeitet Mails von sich selbst nicht und nimmt höchstens 10 neue Tickets je Absender und Stunde an; der Rest wartet in der Prüfung.],
  [Dieselbe Mail zweimal], [Jede Mail wird nur einmal verarbeitet, auch nach einem Neustart.],
  [Postfach nicht erreichbar], [Die Einrichtungsseite und „Plattform-Zustand“ zeigen den Fehler; Mails bleiben im Postfach und werden nachgeholt.],
)

#pagebreak()
= Rechte, Datenschutz, KI-Zugang, Einrichtung
#grid(columns: (1fr, 1fr), gutter: 10mm,
  [
    == Wer darf was
    - Einrichten und ein-/ausschalten: nur die Administration, mit eigenem Recht; wird protokolliert.
    - „E-Mail zur Prüfung“: nur, wer alle Tickets bearbeiten darf. Nur an einem Standort Berechtigte sehen sie nicht, weil eine Mail noch keinen Standort hat.
    - Das Ticket selbst: dieselben Regeln wie jedes andere.
    == Datenschutz
    - Mails können Persönliches enthalten, in einer Klinik auch Patientendaten.
    - Turaco speichert Ticket und Anhänge, nicht die Rohmail. Nicht zugeordnete Mails werden in Turaco nach 14 Tagen gelöscht.
    - Im Protokoll stehen Vorgänge, keine Mailinhalte.
    - Verarbeitete Mails liegen im Postfach im Ordner „Turaco/Erledigt“. Wie lange, stellt die IT dort ein (Vorschlag 30 Tage).
    == KI-Zugang (MCP)
    Alles, was oben geht, geht auch über einen angeschlossenen KI-Helfer, mit denselben Rechten: Status und Prüfliste lesen; anlegen, anhängen, verwerfen, Einstellungen und Ein/Aus vorschlagen. Ausgeführt wird erst, wenn ein Mensch bestätigt. Passwörter sieht er nie.
  ],
  [
    == Was die IT einrichten muss
    + Ein eigenes Postfach, z. B. it-hilfe\@…
    + Zugang bei Microsoft 365: in Microsoft Entra eine App anlegen, per Exchange-Befehl auf *dieses eine* Postfach beschränken; Verzeichnis-ID und Anwendungs-ID in Turaco eintragen.
    + Sonst: Benutzername in Turaco eintragen (IMAP, der übliche Abholweg).
    + Passwort bzw. Schlüssel als Datei auf den Turaco-Server legen.
    + E-Mail-Versand von Turaco einrichten, falls noch nicht geschehen.
    + Prüfen, dass der Mailserver die Echtheit markiert (SPF/DKIM/DMARC der eigenen Domäne).
    + Für Anhänge: Dateispeicher und Virenscanner.
    + In Turaco eintragen, „Verbindung prüfen“, Testmail schicken.
    == Technisch (kurz)
    Ein Abholweg für Microsoft 365 und andere Server (IMAP, verschlüsselt, nur ausgehend). Das braucht eine neue Programmbibliothek und vorher eine schriftliche Architekturentscheidung. Echte Prüfung gegen Microsoft 365 erst mit einem Test-Mandanten.
  ],
)

#pagebreak()
= Deine Entscheidungen
== 1. Bauen wir „Tickets per E-Mail“?
*Empfehlung: Ja.* Es schließt die Lücke für alle, die nicht angemeldet melden können oder wollen. Ausgeschaltet, bis es jemand einschaltet.\
Alternativen: später; oder nur Antworten per Mail, keine neuen Tickets.

== 2. Unbekannte Absender
*Empfehlung: In die Prüfung, ohne automatische Antwort.* Die IT wird benachrichtigt und hat 14 Tage, die Mail zuzuordnen; danach löscht Turaco sie. Nichts füllt die Warteschlange.\
Alternativen: sofort ein Ticket (schnell, aber auch Werbung wird Ticket); oder verwerfen (dann fehlt genau, wer vom privaten Handy schreibt).

== 3. Steht die Antwort der IT in der Mail?
*Empfehlung: Ja, bei per Mail gemeldeten Tickets.* Sonst kann jemand, der nicht hineinkommt, die Antwort nicht lesen. Interne Notizen gehen nie raus. Heute enthalten die Mails von Turaco nur Titel und Link.\
Folge: Der Antworttext liegt dann auch in Postfächern, bei gesetztem Haken auch bei einem privaten Anbieter (Seite 7). Alternative: nur Link wie heute; dann liest die Antwort nur, wer in Turaco hineinkommt.

== So sähe die Mail an Anna aus (Vorschlag für Entscheidung 3 = Ja)
#block(stroke: 0.6pt + luma(190), radius: 4pt, inset: 9pt, width: 75%)[
  *Von:* IT-Hilfe \<it-hilfe\@klinik.example\> #h(1fr) *Betreff:* [IT-000142] Drucker auf Station 3 druckt nicht mehr\
  #v(2pt)
  Jonas Weber hat geantwortet:\
  „Hallo Anna, bitte den Drucker einmal ganz ausschalten, 30 Sekunden warten und wieder einschalten. Blinkt er danach noch?“\
  #v(2pt)
  Antworten Sie einfach auf diese Mail. Oder öffnen Sie das Ticket in Turaco.
]
