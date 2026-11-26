<div align="center">

<img src="build/appicon.png" alt="TetraDrop Logo" width="96" height="96" />

# TetraDrop

**Локальный обмен файлами между телефоном и ПК по Wi-Fi через QR-код**

[![Platform](https://img.shields.io/badge/Platform-Windows%2010%20%2F%2011-0078D6?style=for-the-badge&logo=windows)](https://github.com/FindingSelfInDespair/TetraDrop/releases/latest)
[![Built with](https://img.shields.io/badge/Go%20%2B%20Wails-v2-00ADD8?style=for-the-badge&logo=go)](https://wails.io/)
[![Release](https://img.shields.io/github/v/release/FindingSelfInDespair/TetraDrop?style=for-the-badge&color=10b981)](https://github.com/FindingSelfInDespair/TetraDrop/releases/latest)

[⬇️ **Скачать TetraDrop.exe (v1.0.1)**](https://github.com/FindingSelfInDespair/TetraDrop/releases/latest)

</div>

<p align="center">
  <img width="620" alt="TetraDrop_5vX0V9NZlL" src="https://github.com/user-attachments/assets/6600340c-9d5b-478e-b01f-80323da6adf1" alt="TetraDrop PC" />
  &nbsp;&nbsp;&nbsp;
  <img width="280" alt="IMG_20261123_030210" src="https://github.com/user-attachments/assets/b6af9e31-6f59-437b-bc00-9f332b215f28" alt="TetraDrop Mobile" />
  &nbsp;&nbsp;&nbsp;
  <img width="280" alt="IMG_20261123_030219" src="https://github.com/user-attachments/assets/19310e3b-790b-4939-be03-75130ed746dc" alt="TetraDrop Mobile" />
</p>

---

## ✨ О программе

**TetraDrop** превращает компьютер в локальную точку обмена файлами - как AirDrop, только работает с любым **iPhone** и **Android** без установки приложений на телефон.

Отсканировал QR-код камерой - и в браузере телефона сразу открывается панель передачи файлов, стриминга видео и быстрого чата для ссылок.

### 🚀 Возможности
- **Ничего лишнего на телефоне** - работает прямо в браузере через локальный Wi-Fi на максимальной скорости и без сжатия фото/видео.
- **Перетаскивание файлов и целых папок** - брось папку в окно на ПК, и на телефоне она скачается одним `.zip` архивом на лету.
- **Умный предпросмотр** - миниатюры и просмотр прямо внутри окна для фото, GIF, видео, аудио (MP3/WAV), PDF и текстовых файлов/кода, с цветовой маркировкой по типам.
- **Стрим видео на телефон** - большие ролики с ПК можно смотреть прямо в браузере телефона с перемоткой, не забивая память.
- **Быстрый чат и ссылки** - удобный обмен текстом и ссылками между ПК и телефоном в обе стороны.
- **Удобное управление** - переименование и удаление полученных файлов прямо из списка, сворачивание в трей к часам и два режима интерфейса ("Обычный" и "Профи").
- **Умная работа с сетью** - автоматически игнорирует виртуальные/VPN адаптеры, поддерживает защиту одноразовым токеном и настройку Брандмауэра в 1 клик.

---

## 📥 Как пользоваться

1. Скачай **`TetraDrop.exe`** из раздела [**Releases**](https://github.com/FindingSelfInDespair/TetraDrop/releases/latest) и запусти его.
2. При первом запуске разреши доступ в окне Брандмауэра Windows.
3. Наведи камеру телефона (или Google Объектив) на QR-код и открой страницу.

> **Важно:** телефон и компьютер должны находиться в одной локальной сети (один роутер / Wi-Fi). Если страница не открывается - проверь, что на устройствах выключен VPN, или воспользуйся кнопкой настройки Брандмауэра во вкладке "Профи".

---

## 🧑‍💻 Сборка из исходников

Требуются [Go](https://go.dev/dl/), [Node.js](https://nodejs.org/) и [Wails CLI v2](https://wails.io/):

```bash
git clone https://github.com/FindingSelfInDespair/TetraDrop.git
cd TetraDrop
wails build -o TetraDrop.exe
```

---

<div align="center">
  Made with ❤️ by <a href="https://github.com/FindingSelfInDespair">tetraquark</a>
</div>
