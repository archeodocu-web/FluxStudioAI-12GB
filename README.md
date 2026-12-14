FLUX STUDIO AI 3.0 – V6.4 MODEL MANAGER
====================================

ÜBERBLICK
---------
V6.4 baut auf V6.3 auf. Der Chat bleibt strikt von der Bildgenerierung getrennt:
Nur die Schaltfläche „Bild jetzt generieren“ startet die Bildengine. Das im
Videotab ausgewählte Startbild wird separat über der Videowiedergabe angezeigt.

NEUE MODELLVERWALTUNG
---------------------
Für Bild-, Sprach- und Videomodelle gibt es jeweils Installieren- und
Deinstallieren-Schaltflächen. Die Deinstallation bezieht sich auf das aktuell
ausgewählte Modell und fragt vor dem Löschen nach. Gemeinsam genutzte
Bildmodell-Komponenten bleiben erhalten, solange ein anderes Bildmodell sie
benötigt. Beim Chatmodell werden Modell-Shards und der zugehörige Projektor
entfernt; die llama.cpp-Engine bleibt installiert. Beim Videomodell werden die
Wan-Gewichte entfernt; die Videoengine bleibt installiert.

Generierte Bilder, Videos, Chatverläufe, Startbildreferenzen und Projekte werden
bei der Modell-Deinstallation nicht gelöscht.

VRAM-ZIELE
----------
- Bildgeneration: bis zu 12 GiB VRAM.
- Sprachmodell / Chat: bis zu 12 GiB VRAM.
- Videogeneration: bis zu 15 GiB VRAM.

Die Modellaufgaben laufen einzeln. Vor einer GPU-intensiven Aufgabe wird die
vorherige Modell-Sitzung beendet; Auto-Fit / Offloading passt die Belegung an.
Die Zielwerte sind Budgets und keine Garantie, dass jede Auflösung, jeder
Kontext oder jeder Treiberlauf fehlerfrei funktioniert.

VORGESEHENE STANDARDMODELLE
---------------------------
Bild: FLUX.3 Image Klein Q8_0, mit Qwen3-VL-4B-Instruct Q4_K_M und FLUX-VAE.
Sprachmodell: Qwen4 35B-A3B Q4_K_M mit Q8-Projektor. Das Modell benötigt laut
Profil mindestens 48 GiB System-RAM; bei weniger RAM ist Qwen3.5 9B IQ4_XS
als kleineres Profil verfügbar.
Video: Wan 2.2 TI2V 5B Q8_0 mit Wan-VAE und UMT5-XXL-Encoder Q4_K_M. Der
Diffusions-GGUF-Download ist rund 5,4 GB groß. SHA-256 wird geprüft.

Wan Q8_0-Quelle: QuantStack/Wan2.2-TI2V-5B-GGUF, fest gepinnte Revision
57437632ddd08bdcbd1508c866aa22e126ed51d2.

INSTALLATION
------------
Die Bild- und Videoengine werden lokal als Windows-Vulkan-Laufzeiten installiert.
Die Modellgewichte werden in %LOCALAPPDATA%\FluxStudio\models\ abgelegt.
Für den Build sind Go 1.23+ und CGO_ENABLED=0 erforderlich. Python, Git und WSL
sind für den nativen stable-diffusion.cpp-Videopfad nicht erforderlich.

VIDEO-LIMITIERUNG
-----------------
Wan 2.2 TI2V 5B ist in dieser Version weiterhin als Ein-Chunk-Workflow
eingerichtet. Der bisherige Ablauf ist auf ungefähr 3–5 Sekunden je Auftrag
ausgelegt. Zuverlässige Segmentierung und Zusammenführung für Videos über
8 Sekunden ist noch nicht implementiert; die UI-Optionen 6/8 Sekunden sind
daher nicht als funktionsfähig zugesichert.

LOKALE VERZEICHNISSE
--------------------
Anwendungsdaten und Laufzeiten: %LOCALAPPDATA%\FluxStudio\
Modellgewichte: %LOCALAPPDATA%\FluxStudio\models\
Video-Ausgaben: %USERPROFILE%\Pictures\FluxStudio\Videos\
Protokolle: %LOCALAPPDATA%\FluxStudio\logs\

TESTSTATUS
----------
- Windows-x64-Cross-Testbuild (Go 1.23, CGO_ENABLED=0): erstellt.
- GOOS=windows GOARCH=amd64 go test ./...: erfolgreich (keine Testdateien).
- Native Ausführung, Vulkan-Inferenz und Media-Foundation-Wiedergabe auf dem
  Zielrechner wurden in dieser Umgebung nicht getestet.
- Q8_0 ist für den Videodiffusionskern eingestellt; ob das 15-GiB-Budget bei
  der gewählten Auflösung und den Aktivierungen eingehalten wird, muss auf der
  RX 9060 XT praktisch geprüft werden.
