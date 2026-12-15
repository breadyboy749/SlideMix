// SlideMix board sketch.
//
// Reads NUM_SLIDERS potentiometers and sends one line per reading over USB
// serial, e.g. "1023|512|0\r\n" (values 0..1023, separated by '|').
// This is the same format deej uses, so deej sketches work with SlideMix too.
//
// Wiring: each slider's wiper to an analog pin, the ends to 5V (or 3.3V) and GND.
// Set BAUD_RATE to the same speed you choose in the app.

const int NUM_SLIDERS = 5;
const int ANALOG_PINS[NUM_SLIDERS] = {A0, A1, A2, A3, A4};
const long BAUD_RATE = 9600;
const unsigned long SEND_INTERVAL_MS = 10;

void setup() {
  for (int i = 0; i < NUM_SLIDERS; i++) {
    pinMode(ANALOG_PINS[i], INPUT);
  }
  Serial.begin(BAUD_RATE);
}

void loop() {
  for (int i = 0; i < NUM_SLIDERS; i++) {
    if (i > 0) {
      Serial.print('|');
    }
    Serial.print(analogRead(ANALOG_PINS[i]));
  }
  Serial.println();  // ends the line with "\r\n"
  delay(SEND_INTERVAL_MS);
}
