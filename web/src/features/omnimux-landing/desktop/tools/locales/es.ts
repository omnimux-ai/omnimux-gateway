/*
Copyright (C) 2023-2026 QuantumNous

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as
published by the Free Software Foundation, either version 3 of the
License, or (at your option) any later version.

This program is distributed in the hope that it will be useful,
but WITHOUT ANY WARRANTY; without even the implied warranty of
MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
GNU Affero General Public License for more details.

You should have received a copy of the GNU Affero General Public License
along with this program. If not, see <https://www.gnu.org/licenses/>.

For commercial licensing, please contact support@quantumnous.com
*/
import { TOOL_PATHS, type ToolKind, type ToolPageContent } from '../paths'

const ES_FAQ: ToolPageContent['faq'] = [
  {
    q: '¿Necesito registrarme o instalar algo?',
    a: 'No. Un enlace público se analiza directamente en tu navegador, con una comprobación única de Cloudflare en el primer uso. Para bajar todo un carrusel de fotos en ZIP hace falta iniciar sesión.',
  },
  {
    q: '¿Cuántas veces puedo usarlo al día?',
    a: 'El uso diario está limitado para evitar abusos y se reinicia a las 00:00 UTC. Al iniciar sesión se obtiene una cuota diaria mayor.',
  },
  {
    q: '¿Qué enlaces son compatibles?',
    a: 'Enlaces públicos de vídeos y publicaciones de fotos de TikTok, incluidos enlaces cortos vm.tiktok.com y vt.tiktok.com y texto compartido que incluya un enlace. No se pueden analizar publicaciones privadas, solo para amigos, eliminadas o bloqueadas por región.',
  },
  {
    q: '¿En qué formato se descargan los archivos?',
    a: 'Los vídeos se guardan en MP4. Las publicaciones de fotos conservan el formato original de TikTok (JPEG o WebP), numerado según el orden del carrusel.',
  },
  {
    q: '¿Puedo usar las descargas comercialmente o republicarlas?',
    a: 'Los derechos pertenecen al creador original. Guarda solo contenido que tengas derecho a usar y cita la fuente como referencia. Para material comercial, genera tu propia versión con tu personaje en OmniMux.',
  },
  {
    q: '¿Guardan los enlaces que analizo?',
    a: 'Para evitar abusos registramos brevemente recuentos de solicitudes e IDs de publicación para límites y caché. No almacenamos archivos de vídeo. Consulta la política de privacidad para más detalles.',
  },
]

const ES_TRANSCRIPT_FAQ: ToolPageContent['faq'] = [
  {
    q: '¿De dónde salen las transcripciones?',
    a: 'OmniMux lee las pistas WebVTT publicadas dentro de un vídeo público de TikTok. Muestra tanto subtítulos del creador como subtítulos automáticos cuando están disponibles.',
  },
  {
    q: '¿Por qué un vídeo aparece sin subtítulos nativos?',
    a: 'Los clips solo con música, vídeos sin subtítulos habilitados y carruseles de fotos no contienen pista de subtítulos en TikTok. En ese caso puedes copiar la descripción o guardar el MP4.',
  },
  {
    q: '¿Necesito registrarme o instalar algo?',
    a: 'No. La extracción básica funciona en tu navegador con una verificación única de Cloudflare; al iniciar sesión desbloqueas la traducción y el desglose con IA.',
  },
  {
    q: '¿Cuántas veces puedo usarlo al día?',
    a: 'El uso diario está limitado y se comparte entre las herramientas de TikTok para evitar abusos, reiniciándose a las 00:00 UTC. Al iniciar sesión se obtiene una cuota diaria mayor.',
  },
  {
    q: '¿Qué formatos de exportación admite?',
    a: 'Copia líneas con marcas de tiempo o texto plano directamente, o exporta archivos estándar TXT, SRT y VTT.',
  },
  {
    q: '¿Almacenan los vídeos o subtítulos que analizo?',
    a: 'No almacenamos los archivos de vídeo. Los metadatos de la publicación se guardan en caché un máximo de 30 minutos junto con el conteo diario. Consulta la política de privacidad.',
  },
]

export const es: Record<ToolKind, ToolPageContent> = {
  video: {
    path: TOOL_PATHS.es.video,
    title: 'Descargar vídeos de TikTok — MP4 | OmniMux',
    description:
      'Pega un enlace público de TikTok y guárdalo como MP4 en tu navegador. Después puedes recrear la estructura del vídeo con IA en OmniMux.',
    h1: 'Descargador de vídeos de TikTok',
    subtitle: 'Pega un enlace público de TikTok y guárdalo como MP4',
    stepsTitle: 'Guarda un vídeo de TikTok en 3 pasos',
    steps: [
      {
        title: 'Copia el enlace',
        body: 'En el vídeo de TikTok, pulsa Compartir → Copiar enlace. Funcionan tanto enlaces cortos como completos.',
      },
      {
        title: 'Pega y analiza',
        body: 'Pégalo en el cuadro superior y pulsa Analizar.',
      },
      {
        title: 'Guarda',
        body: 'Previsualízalo y descarga el archivo MP4 a tu dispositivo.',
      },
    ],
    faqTitle: 'Preguntas frecuentes',
    faq: ES_FAQ,
    related: [
      { label: 'Descargador de fotos de TikTok', href: TOOL_PATHS.es.photo },
      {
        label: 'Extractor de subtítulos de TikTok',
        href: TOOL_PATHS.es.transcript,
      },
      {
        label: 'Foto de perfil de TikTok HD',
        href: TOOL_PATHS.es.avatar,
      },
      { label: 'Estudio de influencers IA', href: '/ai-influencer-studio' },
    ],
  },
  photo: {
    path: TOOL_PATHS.es.photo,
    title: 'Descargar fotos de TikTok | OmniMux',
    description:
      'Guarda en orden todas las imágenes originales de un carrusel público de TikTok desde tu navegador o descárgalas en ZIP al iniciar sesión.',
    h1: 'Descargador de fotos de TikTok',
    subtitle:
      'Pega el enlace público de fotos de TikTok y guarda las imágenes originales en orden',
    stepsTitle: 'Guarda fotos de TikTok en 3 pasos',
    steps: [
      {
        title: 'Copia el enlace',
        body: 'En la publicación de fotos de TikTok, pulsa Compartir → Copiar enlace.',
      },
      {
        title: 'Pega y analiza',
        body: 'Pégalo arriba y pulsa Analizar.',
      },
      {
        title: 'Guarda',
        body: 'Descarga las imágenes una a una o inicia sesión para bajarlas todas en un ZIP.',
      },
    ],
    faqTitle: 'Preguntas frecuentes',
    faq: ES_FAQ,
    related: [
      { label: 'Descargador de vídeos de TikTok', href: TOOL_PATHS.es.video },
      {
        label: 'Extractor de subtítulos de TikTok',
        href: TOOL_PATHS.es.transcript,
      },
      {
        label: 'Foto de perfil de TikTok HD',
        href: TOOL_PATHS.es.avatar,
      },
      { label: 'Estudio de influencers IA', href: '/ai-influencer-studio' },
    ],
  },
  transcript: {
    path: TOOL_PATHS.es.transcript,
    title: 'Subtítulos de TikTok — TXT y SRT | OmniMux',
    description:
      'Extrae subtítulos con marcas de tiempo, copia el texto completo o exporta archivos TXT, SRT y VTT desde vídeos públicos de TikTok.',
    h1: 'Extractor de transcripción de TikTok',
    subtitle:
      'Pega un enlace público de TikTok para extraer subtítulos con marcas de tiempo o texto plano',
    stepsTitle: 'Extrae una transcripción de TikTok en 3 pasos',
    steps: [
      {
        title: 'Copia el enlace del vídeo',
        body: 'En el vídeo de TikTok, pulsa Compartir → Copiar enlace o pega el texto compartido.',
      },
      {
        title: 'Extrae los subtítulos',
        body: 'Pulsa Extraer texto para cargar las pistas de subtítulos disponibles y cambiar de idioma.',
      },
      {
        title: 'Copia o exporta',
        body: 'Alterna entre tiempo y texto plano, filtra líneas o descarga TXT, SRT y VTT.',
      },
    ],
    faqTitle: 'Preguntas frecuentes',
    faq: ES_TRANSCRIPT_FAQ,
    related: [
      { label: 'Descargador de vídeos de TikTok', href: TOOL_PATHS.es.video },
      { label: 'Descargador de fotos de TikTok', href: TOOL_PATHS.es.photo },
      {
        label: 'Foto de perfil de TikTok HD',
        href: TOOL_PATHS.es.avatar,
      },
      { label: 'Estudio de influencers IA', href: '/ai-influencer-studio' },
    ],
  },
  avatar: {
    path: TOOL_PATHS.es.avatar,
    title: 'Foto de perfil de TikTok HD — Descargar | OmniMux',
    description:
      'Introduce un @usuario público, enlace de perfil o enlace corto de TikTok para ver y guardar el avatar cuadrado en alta resolución.',
    h1: 'Descargar foto de perfil de TikTok',
    subtitle:
      'Introduce un @usuario público, URL de perfil o enlace corto para guardar el avatar original HD',
    stepsTitle: 'Guarda una foto de perfil de TikTok en 3 pasos',
    steps: [
      {
        title: 'Copia el usuario o enlace',
        body: 'Copia el @usuario, la URL del perfil o cualquier enlace corto vm.tiktok.com.',
      },
      {
        title: 'Obtén el avatar HD',
        body: 'Pégalo arriba y pulsa Obtener avatar para cargar la imagen cuadrada original.',
      },
      {
        title: 'Guarda la imagen',
        body: 'Previsualiza en tamaño completo y descárgala directamente en tu dispositivo.',
      },
    ],
    faqTitle: 'Preguntas frecuentes',
    faq: [
      {
        q: '¿Necesito registrarme o instalar algo?',
        a: 'No. La consulta funciona en tu navegador tras una comprobación única de Cloudflare y comparte la cuota diaria con las demás herramientas de TikTok (reinicio a las 00:00 UTC).',
      },
      {
        q: '¿Puedo descargar avatares de cuentas privadas?',
        a: 'No. Solo se pueden consultar perfiles públicos. Las cuentas privadas, eliminadas o restringidas no están disponibles.',
      },
      {
        q: '¿Por qué a veces el avatar es menor de 1080×1080?',
        a: 'La herramienta devuelve el archivo original más grande subido por el titular de la cuenta; si subió una imagen más pequeña, no se reescala artificialmente.',
      },
      {
        q: '¿Quién posee los derechos de la imagen?',
        a: 'Todos los derechos pertenecen al propietario original de la cuenta. Úsala solo con autorización o como referencia y no suplantes identidades ni clones rostros sin permiso.',
      },
      {
        q: '¿Almacenan los enlaces o avatares consultados?',
        a: 'No guardamos archivos de imagen. Solo se almacena en caché metadata básica hasta 30 minutos junto con el conteo diario para evitar abusos.',
      },
    ],
    related: [
      { label: 'Descargador de fotos de TikTok', href: TOOL_PATHS.es.photo },
      { label: 'Descargador de vídeos de TikTok', href: TOOL_PATHS.es.video },
      {
        label: 'Extractor de subtítulos de TikTok',
        href: TOOL_PATHS.es.transcript,
      },
      { label: 'Todas las herramientas', href: '/es/tools' },
      { label: 'Estudio de influencers IA', href: '/ai-influencer-studio' },
    ],
  },
}
