FLUX STUDIO AI 2.1 – REWORK V5.2 FIXED REFERENCE
========================================

START
-----
Starte FluxStudio_Rework_v5_2.exe aus diesem entpackten Ordner.
Die bisherige V5.1-Datei liegt als FluxStudio_Rework_v5_1_BACKUP.exe bei und kann bei Bedarf als Rückfallversion genutzt werden. Modellordner und vorhandene Daten bleiben unverändert.

CHAT UND LIVE-BILDBEARBEITUNG
-----------------------------
Flux Studio ist nicht nur ein Chatfenster und erzeugt nicht nur Text.
Der lokale Qwen3.5-Assistent kann normal mit dir sprechen und Fragen
beantworten. Sobald du eine konkrete Bildgenerierung oder Bildänderung
beschreibst, erstellt er einen ausführbaren Bildauftrag und startet die
lokale Bildengine automatisch.

Beispiele für Änderungen:
- "Die Farbpalette soll düsterer und stärker entsättigt sein."
- "Mach den Hintergrund kühler und reduziere den Kontrast."
- "Entferne den Busch rechts und erhalte die Bildkomposition."

Wenn die erste Chatantwort den technischen Bildauftragsmarker auslässt,
ruft die Anwendung einen separaten Prompt-Compiler auf. Sollte auch dieser
keinen Prompt liefern, wird die konkrete Nutzeranweisung direkt an die
Bildengine weitergegeben. Reine Fragen wie "Wo ist das Bild?" lösen keine
Generierung aus.

FESTE EINGABEREFERENZ (V5.2)
-----------------------------
Das links angezeigte Eingabebild bleibt unverändert ausgewählt, auch wenn
mehrere neue Bilder erzeugt werden. Jedes neue Ergebnis erscheint ausschließlich
rechts unter „Letztes Ergebnis“ und überschreibt niemals die Eingabereferenz.
Weitere Bildaufträge verwenden weiterhin das ursprünglich ausgewählte
Eingabebild als Referenz. So kann dessen Stil für mehrere unterschiedliche
Motive oder Varianten wiederverwendet werden. Die Auswahl wird auch für den
nächsten Programmstart gespeichert, solange die Quelldatei am selben Pfad liegt.

Soll ein erzeugtes Ergebnis selbst zur neuen Eingabereferenz werden, wähle es
bewusst über „Bild auswählen …“ aus. „Eingabebild entfernen“ entfernt nur die
aktuelle Referenz und ihre gespeicherte Pfadangabe; vorhandene Ergebnisse bleiben
erhalten.

FEHLERBEHEBUNGEN
----------------
1. Chat HTTP 500
   Jede Anfrage enthält genau eine Systemnachricht an Position 0. Unzulässige
   weitere system-Rollen werden aus dem Gesprächsverlauf herausgefiltert.

2. Doppelte Chat-Eingabe
   Ein einziger Gesprächsverlauf und ein einziges Feld "Deine Nachricht".
   Das separate große Bildauftragsfeld ist entfernt.

3. Rechte Bildvorschau
   Die Vorschau wird mit CreateDIBSection aufgebaut. Das beseitigt die zuvor
   protokollierten SetDIBits-Fehler mit 0 kopierten Scanlines. Änderungen an
   den Vorschau-Controls werden an den UI-Thread übergeben; alte Bilder
   bleiben sichtbar, bis ein neuer Bitmap-Frame fertig ist.

ENTHALTEN
---------
- FLUX.2 Klein 9B Q4_0
- FLUX.2 Klein Base 9B Q4_0
- Qwen-Image 2.1 Turbo Q5_0
- Qwen3.5-9B IQ4_XS als lokaler Chat- und Bildverständnis-Assistent
- llama.cpp Vulkan-Chatengine und stable-diffusion.cpp Vulkan-Bildengine
- AMD-Vulkan-/GPU-Erkennung, RAM-Anzeige und Debug-Protokoll

BESTEHENDE MODELLE UND DATEN
----------------------------
Die Anwendung verwendet dieselben lokalen Verzeichnisse und löscht keine
installierten Modelle:
  %LOCALAPPDATA%\FluxStudio\image-engine\
  %LOCALAPPDATA%\FluxStudio\chat-engine\
  %LOCALAPPDATA%\FluxStudio\models\
  %LOCALAPPDATA%\FluxStudio\logs\FluxStudio.log

BUILD- UND TESTSTATUS
---------------------
Windows x64 GUI-Build: erfolgreich.
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go vet ./...: erfolgreich.
Die Anwendung wurde in dieser Umgebung nicht auf deiner AMD RX 9060 XT
mit den installierten Modellen ausgeführt. Bitte zunächst mit einer
unkritischen Bildänderung testen. Die alte Version und Modellordner nicht
löschen, bis der lokale Test abgeschlossen ist.
