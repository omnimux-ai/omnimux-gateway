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
// fork: textos en español de las páginas del Agent alineados con cli/README.md.

import {
  AGENT_PATHS,
  EXAMPLE_TIKTOK_URL,
  type AgentCard,
  type AgentDoctorCheckRow,
  type AgentPageContent,
  type AgentSkillId,
  type AgentStep,
  type AgentTryCase,
} from '../content'

const CLI_STEPS: AgentStep[] = [
  {
    title: 'Instala la CLI',
    command: 'npm install -g @omnimux/cli',
    body: 'Recomendado con npm para incluir las 20 skills. El binario autónomo de install.sh omite la carpeta skill/.',
  },
  {
    title: 'Acceso por flujo dividido',
    command:
      'omnimux login --no-wait\n# Tras aprobar en el navegador:\nomnimux login --resume <flow_id>',
    body: 'Guarda un PAT de cuenta (pat_...). También puedes administrar tokens en la consola.',
    action: { label: 'Gestionar claves', href: '/keys' },
  },
  {
    title: 'Diagnóstico y MCP local',
    command: 'omnimux doctor\nomnimux setup --host claude --dry-run',
    body: 'Verifica canal, formato PAT, enlaces simbólicos, puerta de enlace y previsualiza la config MCP.',
  },
]

const SKILL_STEP: AgentStep = {
  title: 'Instala las Core skills',
  command:
    'npm install -g @omnimux/cli && omnimux skill install --user --target claude',
  body: 'Instala 9 Core skills en el host elegido por defecto. Usa --profile all para instalar las 20.',
}

const CORE_CARDS: AgentCard[] = [
  {
    title: 'Investigación y extracción MP4',
    body: 'Consulta métricas en 7 plataformas y extrae vídeos MP4 reproducibles de 8 plataformas.',
    mock: {
      type: 'checklist',
      rows: [
        { label: 'Métricas', value: 'yt tt rd x xhs dy ig' },
        { label: 'Extracción MP4', value: '8 plataformas compatibles' },
        { label: 'Cronología', value: '0:02 / 0:11 / 0:24' },
        { label: 'Salida', value: 'H.264 Ready', accent: true },
      ],
    },
  },
  {
    title: 'Genera vídeos cortos',
    body: 'Convierte un guion o storyboard en un vídeo corto validado contra el contrato del modelo.',
    mock: {
      type: 'prompt',
      text: 'Generate a 30s TikTok product video from storyboard…',
      icon: 'video',
    },
  },
  {
    title: 'Genera imágenes con IA',
    body: 'Produce creatividades comerciales con identificadores --request-id idempotentes (>=8 caracteres).',
    mock: {
      type: 'prompt',
      text: 'Studio skincare serum product shot, clean light…',
      icon: 'img',
    },
  },
  {
    title: 'AI Influencer Studio',
    body: 'Crea personajes, prueba estilismos, genera locuciones y ejecuta video inspect.',
    mock: { type: 'voice' },
  },
  {
    title: 'Reescalado HD e inspección',
    body: 'Revisa resolución y claridad del clip y aplica reescalado HD listo para publicar.',
    mock: {
      type: 'chips',
      chips: ['video inspect', 'styling', 'Reescalado HD'],
    },
  },
  {
    title: 'TikTok Direct e Inspiration',
    body: 'Consulta plazas tiktok_direct, envía borradores a la bandeja y comparte enlaces Inspiration.',
    mock: {
      type: 'publish',
      rows: [
        {
          title: 'Plazas tiktok_direct',
          meta: '@studio_showcase / seats_vacant: 1',
          status: 'Ready',
        },
        {
          title: 'Enlace Inspiration',
          meta: 'omnimux.ai/s/insp_demo01',
          status: 'Published',
        },
      ],
      chips: [
        'tiktok_direct borradores',
        'Plazas activas',
        'Catálogo Inspiration',
      ],
    },
  },
]

const SKILL_EXTRA_CARDS: AgentCard[] = [
  {
    title: 'Recreación desde vídeo guía',
    body: 'Analiza el hook y el ritmo de un vídeo viral y recréalo adaptado a tu producto.',
    mock: {
      type: 'chips',
      chips: ['recreate analyze', 'Desglose', 'Vista dry-run'],
    },
  },
  {
    title: 'Generador de carrusel TikTok',
    body: 'Prepara portadas, texto por diapositiva y borradores fotográficos para tiktok_direct.',
    mock: {
      type: 'chips',
      chips: ['Portada', 'Texto por vista', 'Borrador foto'],
    },
  },
]

const DOCTOR_CHECKS: AgentDoctorCheckRow[] = [
  {
    id: 'cli',
    status: 'pass',
    detail: 'Detecta canal npm, fuente o binario y versión de Node',
  },
  {
    id: 'auth',
    status: 'pass',
    detail: 'Valida token PAT y alerta si hay una clave sk- mal ubicada',
  },
  {
    id: 'skills',
    status: 'warn',
    detail: 'Revisa desajustes por host y enlaces rotos dangling_link',
  },
  {
    id: 'gateway',
    status: 'pass',
    detail: 'Prueba /api/status y /api/user/self (admite --offline)',
  },
]

const SKILL_SUMMARIES: Record<AgentSkillId, string> = {
  omnimux:
    'Enrutador central, login dividido, tokens, doctor, setup y MCP stdio',
  'omnimux-research':
    'Métricas en 7 redes y extracción de MP4 reproducibles en 8 plataformas',
  'omnimux-influencer':
    'Diseño de avatar, styling, vídeo, reescalado HD y video inspect',
  'omnimux-social':
    'Plazas tiktok_direct, borradores y compartición en Inspiration',
  'recreate-viral-video':
    'Desglose de clips virales y recreación estructurada por producto',
  'video-analysis': 'Transcripciones, comentarios y análisis del hook inicial',
  'video-creation':
    'Selección de modelos de vídeo, envío y seguimiento de tareas',
  'image-creation': 'Descubrimiento de modelos de imagen y producción visual',
  'slideshow-creation':
    'Planificación de carruseles y borradores de fotos TikTok',
  'video-script-creation': 'Guiones de conversión y ganchos para vídeos cortos',
  'video-prompt-generation':
    'Redacción de prompts ajustados a la ficha del modelo',
  'ugc-commerce-video-skill':
    'Vídeos UGC de reseña con personaje digital consistente',
  'video-storyboard': 'Guion gráfico multi-plano y transiciones de cámara',
  'video-storyboard-planning':
    'Planificación de ritmo y lista de tomas comerciales',
  'social-card': 'Tarjetas informativas legibles para redes sociales',
  'image-recreation':
    'Carga de referencias y recreación de escenas de producto',
  'product-image-set': 'Planificación de sets fotográficos multiescena',
  'multi-angle-product-image':
    'Vistas desde múltiples ángulos con iluminación uniforme',
  'a-plus-content':
    'Estructuras visuales A+ para fichas de comercio electrónico',
  infographic: 'Infografías comparativas en alta resolución',
}

const TRY_CASES: AgentTryCase[] = [
  {
    label: 'Extracción MP4 y análisis de hook',
    prompt: `Extrae la transcripción y guarda el MP4 reproducible: ${EXAMPLE_TIKTOK_URL}`,
    trace: `$ omnimux research transcript "${EXAMPLE_TIKTOK_URL}"\n$ omnimux research video \\\n  "${EXAMPLE_TIKTOK_URL}" --output ./ref.mp4\n-> Hook: Contraste de problema (00:00 - 00:03)\n-> Video: Guardado ./ref.mp4 (MP4 H.264)`,
  },
  {
    label: 'Estilismo, inspección y reescalado HD',
    prompt:
      'Inspecciona la resolución local, previsualiza styling y reescala en HD',
    trace:
      '$ omnimux influencer video inspect --video ./clip.mp4 --mode motion\n$ omnimux influencer styling create --subject ./portrait.png --template costume=costume-smart-trench:default --dry-run\n$ omnimux influencer upscale create --media-type video --source-task tsk_102 --request-id upscale-001 --yes\n-> request-id=upscale-001 (clave idempotente >=8 caracteres)',
  },
  {
    label: 'Plazas tiktok_direct y borrador',
    prompt:
      'Comprueba las plazas disponibles y envía final.mp4 como borrador a TikTok',
    trace:
      '$ omnimux social seats\n-> seats_purchased: 2, seats_occupied: 1, seats_vacant: 1\n$ omnimux social post --provider tiktok_direct --accounts 12 --file ./final.mp4 --is-aigc=true --idempotency-key tt-draft-001\n-> Enviado a la bandeja de borradores de TikTok',
  },
  {
    label: 'Catálogo Inspiration y publicación',
    prompt:
      'Consulta plantillas públicas populares y publica el resultado compartido',
    trace:
      '$ omnimux inspiration public --type video --sort hot --page-size 5\n$ omnimux inspiration publish --category product-ads --title "Studio bottle" --prompt ./prompt.txt --media ./final.mp4 --expire 3days\n-> share_url: https://omnimux.ai/s/insp_demo01',
  },
]

const FAQ: { q: string; a: string }[] = [
  {
    q: '¿Por qué usar npm en lugar de install.sh cuando se utilizan Skills?',
    a: 'npm install -g @omnimux/cli incluye las 20 skills planas (9 Core + 11 Library). El binario instalado por install.sh no incluye el directorio skill/.',
  },
  {
    q: '¿Qué diferencia hay entre OMNIMUX_ACCESS_TOKEN y las claves sk-?',
    a: 'OMNIMUX_ACCESS_TOKEN guarda el PAT de tu cuenta (pat_..., obtenido con omnimux login --no-wait). Las claves sk- de modelo se resuelven en memoria mediante omnimux tokens.',
  },
  {
    q: '¿Cuántas skills se instalan por defecto?',
    a: 'omnimux skill install --user --target <host> instala solo 9 Core skills para no saturar el contexto del agent. Usa --profile all para las 20 o --only <id> para ampliar.',
  },
  {
    q: '¿Qué es https://omnimux.ai/agents.md?',
    a: 'Una guía estructurada para agentes de IA. Comparte esa URL con Claude Code, Codex o Cursor para que instalen la CLI, sincronicen skills y ejecuten omnimux doctor.',
  },
  {
    q: '¿Existe un servidor MCP remoto en la nube?',
    a: 'Sí, ambos modos conviven: conecta clientes OAuth 2.1 PKCE a https://omnimux.ai/api/mcp con ?toolsets= y topes de gasto, o usa omnimux mcp serve en local por stdio.',
  },
  {
    q: '¿Tiene algún coste adicional?',
    a: 'Sin suscripciones; la CLI, las skills y el MCP local no añaden recargo propio. El consumo usa el saldo habitual de la consola (paquetes de prueba de pago y créditos por uso).',
  },
  {
    q: '¿Qué plataformas y flujos de publicación están soportados?',
    a: 'La investigación abarca métricas en 7 redes y extracción de MP4 reproducibles en 8 plataformas; la mejora se centra en video inspect y reescalado HD; TikTok opera con tiktok_direct para plazas y borradores.',
  },
  {
    q: '¿Cómo diagnostico fallos tras la instalación?',
    a: 'Ejecuta omnimux doctor para comprobar canal, formato de token, enlaces rotos y red. Usa omnimux skill update --user si necesitas resincronizar.',
  },
]

const SHELL = {
  stepLabel: 'Configuración',
  hostAria: 'Selecciona tu host Agent local',
  hostCustomLabel: '--dir personalizado',
  hostPathLabel: 'Ruta de destino y parámetro CLI',
  hostMcpLabel: 'Modo recomendado por host',
  hostMcpNotes: {
    claude:
      'Usa HTTP OAuth 2.1 nativo (14 herramientas) por defecto, más stdio local de 18 herramientas',
    codex:
      'Usa codex mcp add nativo (14 herramientas) por defecto, más stdio local de 18 herramientas',
    cursor:
      'Configura Streamable HTTP remoto en mcp.json o fusiona stdio local con setup',
    workbuddy:
      'Usa omnimux setup --host workbuddy para 18 herramientas curadas (bajo límite de 80) + skills',
    openclaw:
      'Ideal con @omnimux/cli, --target auto para skills y comandos en script',
    custom:
      'Conecta vía https://omnimux.ai/api/mcp o ejecuta omnimux mcp serve en cualquier proyecto',
  },
  agentPromptTitle: 'Indica a tu agent que lea agents.md y elija vía',
  agentPromptTag: 'GET /agents.md',
  agentPromptTemplate:
    'Lee https://omnimux.ai/agents.md y configura OmniMux para {host}: HTTP OAuth 2.1 remoto cuando exista soporte nativo, @omnimux/cli stdio local (18 herramientas) en escritorio o CLI + Skills ({targetArg}) en terminal, y verifica la conexión.',
  binaryNote:
    'Nota: El binario autónomo de install.sh excluye skill/; usa npm install -g @omnimux/cli para gestionar skills.',
  tokenNote:
    'No pongas claves sk- en OMNIMUX_ACCESS_TOKEN; autentícate con omnimux login y valida con omnimux doctor.',
  compatTitle: 'Compatible con los principales agents locales',
  compatLead:
    'Instalación dirigida para Claude Code, Codex, Cursor, WorkBuddy y OpenClaw con MCP stdio local.',
  flowLabels: {
    agents: 'Tu agent local',
    hub: 'OmniMux CLI / Skills',
    caps: 'Capacidades reales en producción',
  },
  diagTitle: 'Diagnóstico y MCP stdio local',
  diagLead:
    'Verifica credenciales y enlaces con omnimux doctor o configura el servidor MCP stdio con omnimux setup.',
  doctorTitle: 'Controles de omnimux doctor',
  doctorCols: { check: 'Control', status: 'Estado', detail: 'Qué verifica' },
  doctorChecks: DOCTOR_CHECKS,
  mcpTitle: 'Configuración MCP stdio local',
  mcpLead: 'Comandos seguros para el host seleccionado:',
  mcpNote:
    'omnimux mcp tools --read-only excluye gestión de secretos y comandos de instalación recursiva.',
  catalogTitle: '20 skills planas (9 Core / 11 Library)',
  catalogLead:
    'Las 9 Core skills cubren el uso diario sin inflar el prompt; añade las 11 Library bajo demanda con --only.',
  catalogTabs: {
    core: 'Core por defecto (9)',
    library: 'Library bajo demanda (11)',
    all: 'Todas las skills (20)',
  },
  catalogTierChips: { core: 'Core', library: 'Library' },
  catalogDetailLabels: {
    install: 'Comando para este host',
    cli: 'Comandos CLI asociados',
    tierCore: 'CORE POR DEFECTO',
    tierLibrary: 'LIBRARY BAJO DEMANDA',
  },
  skillSummaries: SKILL_SUMMARIES,
  coreTitle: 'Capacidades disponibles hoy',
  coreLead:
    'Solo listamos funciones respaldadas por rutas reales: extracción en 8 plataformas, Influencer Studio, reescalado, tiktok_direct e Inspiration.',
  copy: 'Copiar',
  copied: 'Copiado',
  kindAria: 'Entrada del Agent',
  kindMcp: 'MCP',
  kindCli: 'CLI',
  kindSkills: 'Skills',
  mcpSection: {
    title: 'Streamable HTTP alojado y puente stdio local',
    lead: 'Conecta clientes sin instalación mediante OAuth 2.1 PKCE (14 herramientas en 7 toolsets), o usa @omnimux/cli por stdio local para exponer 18 herramientas curadas de dominio y skills.',
    remoteTab: 'HTTP Remoto (OAuth 2.1)',
    stdioTab: 'Puente Stdio Local',
    endpointLabel: 'Endpoint MCP remoto',
    configLabel: 'Fragmento de configuración',
    stdioInspectLabel: 'Inspeccionar herramientas CLI y skills locales',
    readOnlyFilter: 'Solo herramientas de lectura',
    allToolsets: 'Todos los toolsets (7)',
    toolCountLabel: 'Herramientas activas: {count}',
    readOnlyBadge: 'Solo lectura',
    writeBadge: 'Escritura / Medido',
    anyGrantScope: 'Cualquier sesión OAuth autenticada',
    stdioToolsetNote:
      'Stdio local (omnimux mcp serve) expone por defecto 18 herramientas de dominio curadas (manteniendo omnimux_assets_catalog/list/resolve) y recursos omnimux://skills/*, con --toolsets y --read-only (o --surface full para todas las hojas CLI); en HTTP remoto usa ?toolsets= para sus 14 herramientas OAuth.',
    remoteReadOnlyNote:
      'En HTTP remoto el acceso de solo lectura se define mediante los permisos seleccionados en /oauth/consent.',
    oauthHint:
      'El acceso remoto usa OAuth 2.1 PKCE en /oauth/consent con límites por solicitud y diarios, revocable en cualquier momento desde /security.',
    securityLinkLabel: 'Gestionar clientes conectados',
    stdioAuthHint:
      'Stdio local usa tu PAT de omnimux login (OMNIMUX_ACCESS_TOKEN) sin pasar por el consentimiento OAuth del navegador.',
    keysLinkLabel: 'Gestionar claves',
    toolsets: {
      account: {
        label: 'account',
        summary:
          'Consulta perfil de cuenta, saldo de créditos e historial de uso.',
      },
      media: {
        label: 'media',
        summary:
          'Lista modelos activos, estima costes, sube archivos y consulta tareas.',
      },
      influencer: {
        label: 'influencer',
        summary:
          'Gestiona avatares digitales, inicia creaciones y analiza clips de referencia.',
      },
      inspiration: {
        label: 'inspiration',
        summary:
          'Busca plantillas públicas y ejemplos creativos en Inspiration.',
      },
      social: {
        label: 'social',
        summary: 'Inspecciona cuentas TikTok vinculadas y entrega borradores.',
      },
      research: {
        label: 'research',
        summary:
          'Extrae métricas de creadores, transcripciones y MP4 reproducibles.',
      },
      relay: {
        label: 'relay',
        summary:
          'Ejecuta llamadas de modelos a través del gateway dentro de tus límites.',
      },
    },
    tools: {
      omnimux_account_info:
        'Obtiene identidad de cuenta, plan y saldo de créditos.',
      omnimux_usage_logs: 'Lee registros recientes de solicitudes y gasto.',
      omnimux_models_list:
        'Lista los modelos de texto, imagen, audio y vídeo disponibles.',
      omnimux_estimate_cost:
        'Calcula el gasto estimado en créditos antes de ejecutar.',
      omnimux_file_upload:
        'Sube multimedia de entrada y devuelve la referencia del gateway.',
      omnimux_task_get: 'Consulta el estado y salidas de una tarea asíncrona.',
      omnimux_influencer_assets:
        'Lista personajes digitales guardados y ranuras de estilo.',
      omnimux_influencer_create:
        'Inicia un trabajo de imagen o vídeo para AI Influencer.',
      omnimux_influencer_analyze:
        'Analiza la estructura y rasgos de un vídeo de referencia.',
      omnimux_inspiration:
        'Busca plantillas públicas y ganchos en Inspiration.',
      omnimux_social_accounts:
        'Lista plazas sociales conectadas y cupos activos.',
      omnimux_social_post:
        'Envía un borrador de vídeo o carrusel a la bandeja de entrada de TikTok.',
      omnimux_research:
        'Obtiene métricas multiplataforma, subtítulos y enlaces MP4.',
      omnimux_relay_execute:
        'Invoca modelos mediante relay sujeto al límite autorizado.',
    },
    stdioAllToolsets: 'Curado por defecto (18)',
    stdioSurfaceFullToggle: 'Incluir superficie extendida (--surface full)',
    stdioFullSurfaceNote:
      'Expone 18 herramientas curadas de dominio por defecto para mantenerse por debajo del límite de 80 en WorkBuddy. Activa --surface full para toda la CLI o filtra con --toolsets (incluyendo hosted junto a los grupos por defecto).',
    stdioToolsets: {
      account: {
        label: 'Cuenta y modelos',
        summary:
          'Consulta saldo, registros de consumo y modelos activos (solo lectura).',
      },
      media: {
        label: 'Medios y tareas',
        summary:
          'Sube archivos locales, consulta tareas asíncronas y lee páginas web.',
      },
      assets: {
        label: 'Biblioteca de activos',
        summary:
          'Explora, lista y resuelve entradas independientes de activos (solo lectura).',
      },
      influencer: {
        label: 'AI Influencer',
        summary:
          'Lista activos de personajes y lanza generación o análisis de vídeo.',
      },
      inspiration: {
        label: 'Inspiración',
        summary:
          'Explora casos de inspiración pública o publica enlaces compartidos.',
      },
      social: {
        label: 'Entrega TikTok',
        summary:
          'Revisa cupos tiktok_direct y entrega borradores a la bandeja.',
      },
      research: {
        label: 'Investigación',
        summary:
          'Extrae métricas en 7 plataformas, subtítulos y MP4 en 8 redes.',
      },
      relay: {
        label: 'Relay de modelos',
        summary: 'Ejecuta inferencia unificada sujeta a límites OAuth o PAT.',
      },
      hosted: {
        label: 'Hosted extendido (opcional)',
        summary:
          'Al usar --toolsets hosted se muestran solo estas 2 herramientas opcionales; únelas con comas o usa --surface full para conservar las predeterminadas.',
      },
    },
    stdioTools: {
      omnimux_account_info:
        'Obtiene identidad de cuenta, plan y saldo disponible (solo lectura).',
      omnimux_usage_logs:
        'Consulta logs recientes de peticiones y consumo de créditos (solo lectura).',
      omnimux_models_list:
        'Lista los modelos de texto, imagen, audio y vídeo habilitados (solo lectura).',
      omnimux_file_upload:
        'Sube archivos locales y devuelve referencias de gateway.',
      omnimux_task_get:
        'Consulta estado y salidas de tareas asíncronas (solo lectura).',
      omnimux_web_read:
        'Extrae contenido limpio y metadatos de páginas web (solo lectura).',
      omnimux_assets_catalog:
        'Consulta categorías y conteos del catálogo de activos (solo lectura).',
      omnimux_assets_list:
        'Lista activos reutilizables locales o alojados (solo lectura).',
      omnimux_assets_resolve:
        'Resuelve un ID de activo en referencias descargables (solo lectura).',
      omnimux_influencer_assets:
        'Lista personajes digitales guardados y ranuras (solo lectura).',
      omnimux_influencer_create:
        'Inicia creación de imagen, styling o vídeo AI Influencer.',
      omnimux_influencer_analyze:
        'Analiza gancho, ritmo y estructura de un vídeo de referencia.',
      omnimux_inspiration_browse:
        'Explora la biblioteca pública de inspiración (solo lectura).',
      omnimux_inspiration_publish:
        'Publica resultados como enlaces compartibles de Inspiration.',
      omnimux_social_accounts:
        'Lista plazas sociales conectadas y cupos diarios (solo lectura).',
      omnimux_social_post:
        'Entrega borradores de vídeo o carrusel a la bandeja de TikTok.',
      omnimux_research:
        'Extrae métricas, subtítulos y MP4 reproducibles en 8 redes (solo lectura).',
      omnimux_relay_execute:
        'Invoca modelos mediante relay sujeto al límite autorizado.',
      omnimux_hosted_read:
        'Grupo opcional: llamadas extra de solo lectura alojadas (solo lectura).',
      omnimux_hosted_write:
        'Grupo opcional: operaciones extra de escritura alojadas.',
    },
  },
  trackBridge: {
    label: 'Tres vías convergentes',
    links: [
      {
        kind: 'cli' as const,
        title: 'CLI y diagnóstico (@omnimux/cli)',
        summary:
          'Ejecuta flujos en terminal, omnimux doctor y automatización en scripts.',
      },
      {
        kind: 'skills' as const,
        title: 'Agent Skills (9 Core + 11 Library)',
        summary:
          'Sincroniza guías de trabajo ligeras en los directorios locales de skills.',
      },
    ],
  },
  ctaTitle: 'Listo para conectar tu agent',
  ctaBody:
    'Consulta la guía estándar agents.md o administra tus tokens de acceso.',
  ctaButton: 'Gestionar claves',
  agentsGuideLabel: 'Ver agents.md',
  faqTitle: 'Preguntas frecuentes',
}

const MCP_STEPS: AgentStep[] = [
  {
    title: 'Conecta el endpoint o puente stdio',
    command:
      'claude mcp add --transport http omnimux https://omnimux.ai/api/mcp',
    body: 'Usa Streamable HTTP alojado para clientes OAuth 2.1 sin instalación o omnimux mcp serve en entorno local.',
  },
  {
    title: 'Aprueba alcances y topes de gasto',
    command: 'https://omnimux.ai/oauth/consent',
    body: 'En el flujo OAuth 2.1 PKCE elige los permisos exactos, vincula tu API key y fija topes por petición y por día.',
    action: { label: 'Clientes MCP conectados', href: '/security' },
  },
  {
    title: 'Verifica herramientas activas',
    command: 'claude mcp get omnimux\nomnimux mcp tools --surface curated',
    body: 'HTTP remoto sirve 14 herramientas en 7 grupos (?toolsets=); stdio local expone por defecto 18 herramientas de dominio curadas y omnimux://skills/* (--toolsets, --read-only o --surface full).',
  },
]

export const es: Record<'mcp' | 'cli' | 'skills', AgentPageContent> = {
  mcp: {
    ...SHELL,
    agentPromptTemplate:
      'Lee https://omnimux.ai/agents.md y conecta {host} a OmniMux MCP: prioriza HTTP remoto OAuth 2.1 en https://omnimux.ai/api/mcp si hay soporte nativo, o usa stdio local con @omnimux/cli (18 herramientas curadas) y verifica las herramientas activas.',
    path: AGENT_PATHS.es.mcp,
    title: 'OmniMux MCP | Streamable HTTP OAuth 2.1 y Stdio Local',
    description:
      'Conecta Claude Code, Cursor, Codex y WorkBuddy a https://omnimux.ai/api/mcp con OAuth 2.1 (7 toolsets, 14 herramientas) o usa omnimux mcp serve en local.',
    badge: 'MCP Streamable HTTP / OAuth 2.1 PKCE',
    h1: 'Conecta tu cliente IA directamente mediante OmniMux MCP',
    subtitle:
      'HTTP Streamable con límites OAuth 2.1 (14 herramientas en 7 toolsets), junto a @omnimux/cli por stdio local con 18 herramientas curadas de dominio y recursos de skills.',
    compatLead:
      'Compatible con Claude Code, Codex, Cursor, WorkBuddy y OpenClaw vía HTTP remoto OAuth 2.1 o puente stdio local.',
    steps: MCP_STEPS,
    hubTitle: 'OmniMux MCP',
    hubSub: 'HTTP OAuth 2.1 / Stdio Local',
    flowCaps: [
      {
        title: 'Consentimiento OAuth 2.1 PKCE',
        body: 'Permisos acotados, topes diarios y revocación en /security',
      },
      {
        title: 'Filtros por transporte',
        body: 'Recorta HTTP remoto con ?toolsets= y stdio local con --toolsets, --read-only o --surface',
      },
      {
        title: 'HTTP remoto y puente stdio',
        body: '14 herramientas OAuth en /api/mcp o 18 herramientas curadas vía mcp serve',
      },
    ],
    cards: CORE_CARDS,
    tryTitle: 'Trazas MCP',
    tryHeading: 'Llamadas tipadas bajo control de consumo',
    tryBody:
      'Explora flujos reales ejecutados con herramientas MCP y topes autorizados.',
    tryCases: TRY_CASES,
    faq: FAQ,
  },
  cli: {
    ...SHELL,
    trackBridge: {
      label: 'Tres vías convergentes',
      links: [
        {
          kind: 'mcp' as const,
          title: 'Protocolo MCP (14 / 18 herramientas)',
          summary:
            'Conecta Claude Code, Codex y WorkBuddy vía HTTP remoto OAuth 2.1 o stdio local.',
        },
        {
          kind: 'skills' as const,
          title: 'Agent Skills (20 Packs)',
          summary:
            'Sincroniza 9 Core + 11 Library en el directorio local de tu agent.',
        },
      ],
    },
    path: AGENT_PATHS.es.cli,
    title: 'OmniMux CLI | Investigación, IA e Hilos TikTok',
    description:
      'Instala @omnimux/cli para extraer MP4 en 8 redes, styling y reescalado IA, borradores tiktok_direct, doctor y MCP stdio local.',
    badge: 'Agent-First CLI v0.9 / agents.md',
    h1: 'Una CLI unificada para investigación, estudio IA y TikTok',
    subtitle:
      'Pensada para Claude Code, Codex, Cursor y WorkBuddy con login dividido, diagnóstico omnimux doctor y 20 skills por niveles.',
    steps: CLI_STEPS,
    hubTitle: 'omnimux',
    hubSub: 'npm install / doctor check',
    flowCaps: [
      {
        title: 'Investigación y MP4',
        body: 'Métricas en 7 redes y extracción MP4 en 8',
      },
      {
        title: 'Influencer y HD',
        body: 'Diseño, styling, video inspect y reescalado HD',
      },
      {
        title: 'Borradores e Inspiration',
        body: 'Plazas tiktok_direct y catálogo Inspiration',
      },
    ],
    cards: CORE_CARDS,
    tryTitle: 'Casos prácticos',
    tryHeading: 'Comandos reales validados por contrato',
    tryBody:
      'Selecciona un caso para ver los comandos ejecutables y reglas de --request-id (>=8 caracteres).',
    tryCases: TRY_CASES,
    faq: FAQ,
  },
  skills: {
    ...SHELL,
    trackBridge: {
      label: 'Tres vías convergentes',
      links: [
        {
          kind: 'mcp' as const,
          title: 'Protocolo MCP (14 / 18 herramientas)',
          summary:
            'Conecta HTTP remoto OAuth 2.1 sin instalación o puente stdio local de 18 herramientas.',
        },
        {
          kind: 'cli' as const,
          title: 'CLI y diagnóstico (@omnimux/cli)',
          summary:
            'Automatiza flujos multimedia, login por dispositivo y control omnimux doctor.',
        },
      ],
    },
    path: AGENT_PATHS.es.skills,
    title: 'OmniMux Skills | 9 Core y 11 Packs por Niveles',
    description:
      'Sincroniza 9 Core skills y 11 packs Library mediante npm install -g @omnimux/cli en Claude Code, Codex y WorkBuddy.',
    badge: '20 Flat Skills / Multi-Host Sync',
    h1: 'Skills oficiales planas listas para tu agent local',
    subtitle:
      'Se instalan 9 Core skills por defecto para mantener ligero el contexto, con detección dangling_link en doctor y MCP stdio local.',
    steps: [SKILL_STEP, CLI_STEPS[1], CLI_STEPS[2]],
    hubTitle: 'OmniMux Skills',
    hubSub: '9 Core / 11 Library',
    flowCaps: [
      {
        title: 'Sincronización por host',
        body: 'Compatible con --target claude/codex/workbuddy y --dir',
      },
      {
        title: '9 Core + 11 Library',
        body: 'Amplía selectivamente con --only según tu tarea',
      },
      {
        title: 'Guía agents.md',
        body: 'Comparte /agents.md y el agent configura todo solo',
      },
    ],
    cards: [...CORE_CARDS, ...SKILL_EXTRA_CARDS],
    tryTitle: 'Uso con skills',
    tryHeading: 'Envía un enlace o idea y el agent elige la skill',
    tryBody:
      'Explora las acciones reales de la CLI; los envíos de escritura admiten --dry-run.',
    tryCases: TRY_CASES,
    faq: FAQ,
  },
}
