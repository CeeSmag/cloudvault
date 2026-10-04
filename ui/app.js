// CloudVault — Client Application SPA Engine

const API_BASE = '/api';
const FILES_BASE = '/files';

// Application State
let currentPath = '/';
let fileItems = [];
let clipboard = { path: null, operation: null }; // 'copy' or 'cut'
let currentSort = { field: 'name', asc: true };
let viewMode = 'list'; // 'list' or 'grid'
let searchMode = 'file'; // 'file' or 'dir'
let isSearchRecursive = false;
let currentContextItem = null; // target of right-click or touch-hold
let activeUploadXHR = null;

// DOM Elements Cache
const loginOverlay = document.getElementById('login-overlay');
const loginForm = document.getElementById('login-form');
const loginError = document.getElementById('login-error');
const appLayout = document.getElementById('app-layout');

const fileListView = document.getElementById('file-list-view');
const fileGridView = document.getElementById('file-grid-view');
const fileRowsContainer = document.getElementById('file-rows-container');
const emptyState = document.getElementById('empty-state');
const breadcrumbsNav = document.getElementById('breadcrumbs');

const searchInput = document.getElementById('search-input');
const searchModeToggle = document.getElementById('search-mode-toggle');
const searchModeLabel = document.getElementById('search-mode-label');
const searchModeIcon = document.getElementById('search-mode-icon');
const searchRecursiveCheckbox = document.getElementById('search-recursive');
const searchRecursiveLabel = document.getElementById('search-recursive-label');
const btnSearchClear = document.getElementById('btn-search-clear');

const btnBack = document.getElementById('btn-back');
const btnRefresh = document.getElementById('btn-refresh');
const btnViewList = document.getElementById('btn-view-list');
const btnViewGrid = document.getElementById('btn-view-grid');
const sortSelect = document.getElementById('sort-select');
const btnSortDir = document.getElementById('btn-sort-dir');
const sortDirIcon = document.getElementById('sort-dir-icon');
const itemsCountLabel = document.getElementById('items-count-label');

// Thumbnail In-Memory Caches (keyed by `${item.path}:${modTime}`)
const pdfThumbnailCache = new Map();
const videoThumbnailCache = new Map();

const btnNewMenu = document.getElementById('btn-new-menu');
const newDropdown = document.getElementById('new-dropdown');
const fileUploadInput = document.getElementById('file-upload-input');
const btnTrashView = document.getElementById('btn-trash-view');
const trashBadge = document.getElementById('trash-badge');
const btnStorageStats = document.getElementById('btn-storage-stats');
const storageStatsLabel = document.getElementById('storage-stats-label');
const btnLogout = document.getElementById('btn-logout');

const dropZone = document.getElementById('drop-zone');
const dragOverlay = document.getElementById('drag-overlay');
const dropTargetPath = document.getElementById('drop-target-path');

const uploadDrawer = document.getElementById('upload-drawer');
const uploadDrawerHeader = document.getElementById('upload-drawer-header');
const uploadIconContainer = document.getElementById('upload-icon-container');
const uploadHeaderTitle = document.getElementById('upload-header-title');
const uploadFilename = document.getElementById('upload-filename');
const uploadPercentage = document.getElementById('upload-percentage');
const uploadProgressBar = document.getElementById('upload-progress-bar');
const uploadSpeed = document.getElementById('upload-speed');
const uploadSizeInfo = document.getElementById('upload-size-info');
const uploadCancelBtn = document.getElementById('upload-cancel-btn');
const uploadCancelIcon = document.getElementById('upload-cancel-icon');
const uploadCancelText = document.getElementById('upload-cancel-text');

// Desktop Menus
const wsContext = document.getElementById('workspace-context');
const itemContext = document.getElementById('item-context');

// Mobile Bottom Sheet
const mobileBottomSheet = document.getElementById('mobile-bottom-sheet');
const sheetItemIcon = document.getElementById('sheet-item-icon');
const sheetItemName = document.getElementById('sheet-item-name');
const sheetItemSub = document.getElementById('sheet-item-sub');
const sheetActionsContainer = document.getElementById('sheet-actions-container');
const sheetCancelBtn = document.getElementById('sheet-cancel-btn');

// Modals
const propsModal = document.getElementById('props-modal');
const propsContent = document.getElementById('props-content');
const deleteModal = document.getElementById('delete-modal');
const confirmDeleteBtn = document.getElementById('confirm-delete-btn');
const promptModal = document.getElementById('prompt-modal');
const promptForm = document.getElementById('prompt-form');
const promptTitle = document.getElementById('prompt-title');
const promptInput = document.getElementById('prompt-input');
const trashModal = document.getElementById('trash-modal');
const trashListContainer = document.getElementById('trash-list-container');
const trashEmptyState = document.getElementById('trash-empty-state');
const btnEmptyTrash = document.getElementById('btn-empty-trash');

// Lightbox
const lightbox = document.getElementById('lightbox');
const lbImg = document.getElementById('lb-img');
const lbTitle = document.getElementById('lb-title');
const lbCounter = document.getElementById('lb-counter');
let lbRotation = 0;
let lbScale = 1.0;
let imageSiblings = [];
let currentImageIndex = 0;

// Media Player
const mediaModal = document.getElementById('media-modal');
const mediaModalTitle = document.getElementById('media-modal-title');
const mediaPlayerContainer = document.getElementById('media-player-container');

// PDF Viewer
const pdfModal = document.getElementById('pdf-modal');
const pdfTitle = document.getElementById('pdf-title');
const pdfCanvas = document.getElementById('pdf-canvas');
const pdfHighlightLayer = document.getElementById('pdf-highlight-layer');
const pdfPageInput = document.getElementById('pdf-page-input');
const pdfPageCount = document.getElementById('pdf-page-count');
const pdfZoomVal = document.getElementById('pdf-zoom-val');
const pdfSearchInput = document.getElementById('pdf-search-input');
const pdfSearchMatch = document.getElementById('pdf-search-match');
let pdfDoc = null;
let pdfPageNum = 1;
let pdfScale = 1.0;
let pdfRendering = false;
let pdfPendingPage = null;
let pdfMatches = [];
let pdfCurrentMatchIndex = 0;

// Text Editor
const editorModal = document.getElementById('editor-modal');
const editorFilename = document.getElementById('editor-filename');
const editorStatus = document.getElementById('editor-status');
const editorTextarea = document.getElementById('editor-textarea');
const editorSaveBtn = document.getElementById('editor-save-btn');
const editorWrapBtn = document.getElementById('editor-wrap-btn');
let currentEditingPath = null;
let isEditorWordWrap = false;

// Initialize
document.addEventListener('DOMContentLoaded', () => {
    checkAuthentication();
    initEventListeners();
});

// ================= AUTHENTICATION =================

async function checkAuthentication() {
    try {
        const res = await fetch(`${API_BASE}/fs/list?path=/`);
        if (res.status === 401) {
            showLogin();
        } else if (res.ok) {
            showApp();
            loadPath('/', true);
            updateStorageStats();
        } else {
            showLogin();
        }
    } catch (e) {
        showLogin();
    }
}

function showLogin() {
    loginOverlay.classList.remove('hidden');
    appLayout.classList.add('hidden');
    loginError.classList.add('hidden');
    document.getElementById('password-input').value = '';
    document.getElementById('password-input').focus();
}

function showApp() {
    loginOverlay.classList.add('hidden');
    appLayout.classList.remove('hidden');
    loginError.classList.add('hidden');
}

loginForm.addEventListener('submit', async (e) => {
    e.preventDefault();
    const password = document.getElementById('password-input').value;
    try {
        const res = await fetch(`${API_BASE}/login`, {
            method: 'POST',
            headers: { 'Content-Type': 'application/json' },
            body: JSON.stringify({ password })
        });
        if (res.ok) {
            showApp();
            loadPath('/', true);
            updateStorageStats();
            showToast('Welcome to CloudVault', 'success');
        } else {
            loginError.classList.remove('hidden');
        }
    } catch (err) {
        loginError.classList.remove('hidden');
    }
});

btnLogout.addEventListener('click', async () => {
    try {
        await fetch(`${API_BASE}/logout`, { method: 'POST' });
    } catch (_) {}
    showLogin();
    showToast('Signed out', 'info');
});

// ================= FILE NAVIGATION & LISTING =================

async function loadPath(path) {
    try {
        itemsCountLabel.innerText = 'Loading...';
        const res = await fetch(`${API_BASE}/fs/list?path=${encodeURIComponent(path)}`);
        if (res.status === 401) {
            showLogin();
            return;
        }
        if (!res.ok) throw new Error('Failed to load path');
        
        const data = await res.json();
        currentPath = path.startsWith('/') ? path : '/' + path;
        fileItems = data || [];

        updateNavControls();
        updateBreadcrumbs();
        renderView();
        dropTargetPath.innerText = currentPath;
    } catch (err) {
        showToast(err.message, 'error');
    }
}

function isAtRoot() {
    if (!currentPath) return true;
    const parts = currentPath.split('/').filter(p => p.trim().length > 0);
    return parts.length === 0;
}

function updateNavControls() {
    if (btnBack) {
        btnBack.disabled = isAtRoot();
    }
}

// Parent directory (cd ..) action
if (btnBack) {
    btnBack.addEventListener('click', () => {
        if (!isAtRoot()) {
            const parent = getParentPath(currentPath);
            loadPath(parent);
        }
    });
}

async function refreshCurrentDirectory() {
    if (!btnRefresh || btnRefresh.disabled) return;

    // Debounce & state setup: disable button and trigger rotation animation
    btnRefresh.disabled = true;
    btnRefresh.classList.add('is-refreshing', 'animate-spin');

    const icon = btnRefresh.querySelector('svg') || btnRefresh.querySelector('i') || document.getElementById('refresh-icon');
    if (icon) {
        icon.classList.add('is-refreshing', 'animate-spin');
    }

    try {
        // Enforce minimum animation duration of ~400ms for smooth UX
        await Promise.all([
            loadPath(currentPath, false),
            new Promise(resolve => setTimeout(resolve, 400))
        ]);
        updateStorageStats();
        showToast('Directory refreshed', 'info');
    } catch (err) {
        showToast('Failed to refresh: ' + (err.message || 'Error'), 'error');
    } finally {
        // Guaranteed state reset: re-enable button and clear animation classes and transforms
        btnRefresh.disabled = false;
        btnRefresh.classList.remove('is-refreshing', 'animate-spin');
        btnRefresh.style.transform = '';

        // Unconditionally remove animation classes and transforms from all child elements
        const allChildElements = btnRefresh.querySelectorAll('*');
        allChildElements.forEach(el => {
            el.classList.remove('is-refreshing', 'animate-spin');
            el.style.transform = '';
        });

        const standaloneIcon = document.getElementById('refresh-icon');
        if (standaloneIcon) {
            standaloneIcon.classList.remove('is-refreshing', 'animate-spin');
            standaloneIcon.style.transform = '';
        }
    }
}

if (btnRefresh) {
    btnRefresh.addEventListener('click', (e) => {
        e.preventDefault();
        refreshCurrentDirectory();
    });
}

function updateBreadcrumbs() {
    const parts = currentPath.split('/').filter(p => p.length > 0);
    let html = `
        <span class="inline-flex items-center gap-1.5 px-2 py-1 rounded-md hover:bg-slate-100 cursor-pointer text-slate-800 transition" onclick="loadPath('/')">
            <i data-lucide="home" class="w-3.5 h-3.5 text-blue-600"></i>
            <span>Root</span>
        </span>
    `;

    let accumulated = '';
    parts.forEach((part, index) => {
        accumulated += '/' + part;
        const isLast = index === parts.length - 1;
        const target = accumulated;
        html += `<span class="mx-1 text-slate-300">/</span>`;
        if (isLast) {
            html += `<span class="font-bold text-slate-900 px-1.5 py-1">${part}</span>`;
        } else {
            html += `<span class="hover:text-blue-600 hover:bg-slate-100 px-1.5 py-1 rounded cursor-pointer transition" onclick="loadPath('${target}')">${part}</span>`;
        }
    });

    breadcrumbsNav.innerHTML = html;
    lucide.createIcons();
}

// ================= VIEW RENDERING & SORTING =================

function getFilteredAndSortedItems() {
    let items = [...fileItems];
    const query = searchInput.value.trim().toLowerCase();

    // Client-side filtering when not doing recursive deep search
    if (query && !isSearchRecursive) {
        items = items.filter(item => {
            const name = item.name.toLowerCase();
            if (searchMode === 'file') {
                return !item.is_dir && name.includes(query);
            } else {
                return item.is_dir && name.includes(query);
            }
        });
    }

    // Sorting
    items.sort((a, b) => {
        let valA, valB;
        switch (currentSort.field) {
            case 'name':
                valA = a.name.toLowerCase();
                valB = b.name.toLowerCase();
                break;
            case 'modTime':
                valA = a.modified_at || a.modTime || 0;
                valB = b.modified_at || b.modTime || 0;
                break;
            case 'createTime':
                valA = a.created_at || a.createTime || 0;
                valB = b.created_at || b.createTime || 0;
                break;
            case 'size':
                valA = a.is_dir ? -1 : (a.size_bytes || a.size || 0);
                valB = b.is_dir ? -1 : (b.size_bytes || b.size || 0);
                break;
            case 'type':
                valA = a.is_dir ? '0000_dir' : (a.name.split('.').pop().toLowerCase());
                valB = b.is_dir ? '0000_dir' : (b.name.split('.').pop().toLowerCase());
                break;
            default:
                valA = a.name.toLowerCase();
                valB = b.name.toLowerCase();
        }

        if (valA < valB) return currentSort.asc ? -1 : 1;
        if (valA > valB) return currentSort.asc ? 1 : -1;
        return 0;
    });

    // Directories first when sorting by name asc
    if (currentSort.field === 'name' && currentSort.asc) {
        items.sort((a, b) => (a.is_dir === b.is_dir) ? 0 : a.is_dir ? -1 : 1);
    }

    return items;
}

function renderView() {
    const items = getFilteredAndSortedItems();

    itemsCountLabel.innerText = `${items.length} ${items.length === 1 ? 'item' : 'items'}`;

    if (items.length === 0) {
        fileRowsContainer.innerHTML = '';
        fileGridView.innerHTML = '';
        emptyState.classList.remove('hidden');
        return;
    }
    emptyState.classList.add('hidden');

    if (viewMode === 'list') {
        fileListView.classList.remove('hidden');
        fileGridView.classList.add('hidden');
        renderListView(items);
    } else {
        fileListView.classList.add('hidden');
        fileGridView.classList.remove('hidden');
        renderGridView(items);
    }
    lucide.createIcons();
}

function renderListView(items) {
    fileRowsContainer.innerHTML = '';

    items.forEach(item => {
        const isCut = clipboard.operation === 'cut' && clipboard.path === item.path;
        const iconName = getIconForFile(item);
        const iconColor = item.is_dir ? 'text-blue-500 fill-blue-50' : getIconColorForFile(item.name);
        const sizeStr = item.is_dir ? (item.item_count !== undefined ? `${item.item_count} items` : '--') : formatBytes(item.size_bytes || item.size || 0);
        const modDate = new Date(item.modified_at || item.modTime || 0).toLocaleString();
        const typeStr = item.is_dir ? 'Folder' : (item.name.split('.').pop().toUpperCase() + ' File');

        const row = document.createElement('div');
        row.className = `item-row grid grid-cols-12 gap-3 px-6 py-2.5 hover:bg-blue-50/70 border-b border-slate-100 cursor-pointer text-xs items-center transition ${isCut ? 'item-cut' : ''}`;
        row.dataset.path = item.path;
        row.dataset.name = item.name;
        row.dataset.isdir = item.is_dir;

        row.innerHTML = `
            <div class="col-span-6 sm:col-span-5 flex items-center gap-3 truncate">
                <i data-lucide="${iconName}" class="w-4 h-4 flex-shrink-0 ${iconColor}"></i>
                <span class="truncate font-medium text-slate-800">${escapeHTML(item.name)}</span>
            </div>
            <div class="hidden sm:block col-span-3 text-slate-500 truncate">${modDate}</div>
            <div class="col-span-3 sm:col-span-2 text-slate-500 font-mono text-[11px]">${sizeStr}</div>
            <div class="col-span-3 sm:col-span-2 text-slate-400 truncate">${typeStr}</div>
        `;

        // Click / Double Click interaction
        row.addEventListener('click', (e) => {
            if (e.detail === 1) {
                highlightSelected(row);
            }
        });
        row.addEventListener('dblclick', () => {
            if (item.is_dir) {
                loadPath(item.path);
            } else {
                openItemViewer(item);
            }
        });

        // Context Menu & Touch Hold
        attachContextEvents(row, item);

        fileRowsContainer.appendChild(row);
    });
}

// PDF Thumbnail Renderer & In-Memory Cache
async function loadPdfThumbnail(item, imgElement, placeholderElement) {
    const cacheKey = `${item.path}:${item.modified_at || item.modTime || 0}`;
    if (pdfThumbnailCache.has(cacheKey)) {
        imgElement.src = pdfThumbnailCache.get(cacheKey);
        imgElement.classList.remove('hidden');
        if (placeholderElement) placeholderElement.classList.add('hidden');
        return;
    }

    try {
        if (!window.pdfjsLib) return;
        pdfjsLib.GlobalWorkerOptions.workerSrc = 'https://cdnjs.cloudflare.com/ajax/libs/pdf.js/3.11.174/pdf.worker.min.js';

        const rawUrl = `${API_BASE}/fs/raw?path=${encodeURIComponent(item.path)}`;
        const loadingTask = pdfjsLib.getDocument(rawUrl);
        const pdf = await loadingTask.promise;
        const page = await pdf.getPage(1);

        const unscaledViewport = page.getViewport({ scale: 1.0 });
        const targetDim = 160;
        const scale = Math.min(targetDim / unscaledViewport.width, targetDim / unscaledViewport.height) || 0.3;
        const viewport = page.getViewport({ scale: Math.max(scale, 0.1) });

        const offCanvas = document.createElement('canvas');
        offCanvas.width = Math.round(viewport.width);
        offCanvas.height = Math.round(viewport.height);
        const ctx = offCanvas.getContext('2d');

        await page.render({ canvasContext: ctx, viewport: viewport }).promise;

        let dataUrl;
        try {
            dataUrl = offCanvas.toDataURL('image/webp', 0.7);
        } catch (_) {
            dataUrl = offCanvas.toDataURL('image/jpeg', 0.7);
        }

        pdfThumbnailCache.set(cacheKey, dataUrl);
        imgElement.src = dataUrl;
        imgElement.classList.remove('hidden');
        if (placeholderElement) placeholderElement.classList.add('hidden');
    } catch (err) {
        // Graceful fallback: keep stylized icon visible
        imgElement.classList.add('hidden');
        if (placeholderElement) placeholderElement.classList.remove('hidden');
    }
}

// Video Thumbnail Renderer & In-Memory Cache
function loadVideoThumbnail(item, imgElement, placeholderElement, playBadgeElement) {
    const cacheKey = `${item.path}:${item.modified_at || item.modTime || 0}`;
    if (videoThumbnailCache.has(cacheKey)) {
        imgElement.src = videoThumbnailCache.get(cacheKey);
        imgElement.classList.remove('hidden');
        if (placeholderElement) placeholderElement.classList.add('hidden');
        if (playBadgeElement) playBadgeElement.classList.remove('hidden');
        return;
    }

    const rawUrl = `${API_BASE}/fs/raw?path=${encodeURIComponent(item.path)}`;
    const video = document.createElement('video');
    video.preload = 'metadata';
    video.src = rawUrl;
    video.muted = true;
    video.playsInline = true;

    let timeoutId = setTimeout(() => {
        cleanup();
    }, 8000);

    function cleanup() {
        clearTimeout(timeoutId);
        video.onloadeddata = null;
        video.onseeked = null;
        video.onerror = null;
        video.src = '';
    }

    video.onloadeddata = () => {
        try {
            const seekTime = (video.duration && video.duration < 1.0) ? (video.duration / 2) : 1.0;
            video.currentTime = seekTime;
        } catch (_) {
            cleanup();
        }
    };

    video.onseeked = () => {
        try {
            if (!video.videoWidth || !video.videoHeight) {
                cleanup();
                return;
            }
            const offCanvas = document.createElement('canvas');
            const targetW = 200;
            const targetH = Math.round((targetW / video.videoWidth) * video.videoHeight);
            offCanvas.width = targetW;
            offCanvas.height = targetH;
            const ctx = offCanvas.getContext('2d');
            ctx.drawImage(video, 0, 0, targetW, targetH);

            let dataUrl;
            try {
                dataUrl = offCanvas.toDataURL('image/webp', 0.7);
            } catch (_) {
                dataUrl = offCanvas.toDataURL('image/jpeg', 0.7);
            }

            videoThumbnailCache.set(cacheKey, dataUrl);
            imgElement.src = dataUrl;
            imgElement.classList.remove('hidden');
            if (placeholderElement) placeholderElement.classList.add('hidden');
            if (playBadgeElement) playBadgeElement.classList.remove('hidden');
            lucide.createIcons();
        } catch (err) {
            console.warn('Video thumbnail capture failed:', item.name, err);
        } finally {
            cleanup();
        }
    };

    video.onerror = () => {
        cleanup();
    };
}

function renderGridView(items) {
    fileGridView.innerHTML = '';

    items.forEach(item => {
        const isCut = clipboard.operation === 'cut' && clipboard.path === item.path;
        const iconName = getIconForFile(item);
        const iconColor = item.is_dir ? 'text-blue-500' : getIconColorForFile(item.name);
        const sizeStr = item.is_dir ? '' : formatBytes(item.size_bytes || item.size || 0);

        const card = document.createElement('div');
        card.className = `item-card group relative bg-white border border-slate-200 rounded-2xl p-3 flex flex-col items-center text-center hover:shadow-md hover:border-blue-400 cursor-pointer transition select-none ${isCut ? 'item-cut' : ''}`;
        card.dataset.path = item.path;
        card.dataset.name = item.name;
        card.dataset.isdir = item.is_dir;

        let previewHTML = '';
        if (isImageExtension(item.name) && !item.is_dir) {
            previewHTML = `
                <div class="w-full h-24 mb-2 rounded-xl bg-slate-100 overflow-hidden flex items-center justify-center relative">
                    <img src="${API_BASE}/fs/thumbnail?path=${encodeURIComponent(item.path)}" alt="${escapeHTML(item.name)}" class="w-full h-full object-cover group-hover:scale-105 transition duration-300" loading="lazy">
                </div>
            `;
        } else if (isVideoExtension(item.name) && !item.is_dir) {
            const extUpper = item.name.split('.').pop().toUpperCase();
            previewHTML = `
                <div class="w-full h-24 mb-2 rounded-xl bg-slate-100 overflow-hidden flex items-center justify-center relative video-thumb-container">
                    <div class="video-placeholder flex flex-col items-center justify-center w-full h-full bg-slate-50 group-hover:bg-rose-50 transition">
                        <i data-lucide="film" class="w-8 h-8 text-rose-500 mb-1"></i>
                        <span class="text-[9px] font-bold text-rose-600 uppercase tracking-wider">${escapeHTML(extUpper)}</span>
                    </div>
                    <img class="video-thumb-img w-full h-full object-cover hidden group-hover:scale-105 transition duration-300" alt="${escapeHTML(item.name)}">
                    <div class="video-play-badge hidden absolute inset-0 flex items-center justify-center pointer-events-none">
                        <div class="w-8 h-8 rounded-full bg-slate-900/60 backdrop-blur-xs text-white flex items-center justify-center shadow-md">
                            <i data-lucide="play" class="w-4 h-4 fill-white translate-x-0.5"></i>
                        </div>
                    </div>
                </div>
            `;
        } else if (item.name.toLowerCase().endsWith('.pdf') && !item.is_dir) {
            previewHTML = `
                <div class="w-full h-24 mb-2 rounded-xl bg-slate-100 overflow-hidden flex items-center justify-center relative pdf-thumb-container">
                    <div class="pdf-placeholder flex flex-col items-center justify-center w-full h-full bg-slate-50 group-hover:bg-red-50 transition">
                        <i data-lucide="file-text" class="w-8 h-8 text-red-500 mb-1"></i>
                        <span class="text-[9px] font-bold text-red-600 uppercase tracking-wider">PDF</span>
                    </div>
                    <img class="pdf-thumb-img w-full h-full object-cover hidden group-hover:scale-105 transition duration-300" alt="${escapeHTML(item.name)}">
                </div>
            `;
        } else {
            const extLabel = !item.is_dir ? item.name.split('.').pop().toUpperCase() : '';
            previewHTML = `
                <div class="w-full h-24 mb-2 rounded-xl bg-slate-50 flex flex-col items-center justify-center group-hover:bg-blue-50 transition relative">
                    <i data-lucide="${iconName}" class="w-8 h-8 ${iconColor} mb-1"></i>
                    ${extLabel ? `<span class="text-[9px] font-bold text-slate-400 uppercase tracking-wider">${escapeHTML(extLabel)}</span>` : ''}
                </div>
            `;
        }

        card.innerHTML = `
            ${previewHTML}
            <div class="w-full truncate text-xs font-semibold text-slate-800 mb-0.5" title="${escapeHTML(item.name)}">${escapeHTML(item.name)}</div>
            <div class="text-[11px] text-slate-400 font-mono">${sizeStr}</div>
        `;

        // Asynchronously load Video and PDF thumbnails
        if (isVideoExtension(item.name) && !item.is_dir) {
            const videoImg = card.querySelector('.video-thumb-img');
            const videoPlaceholder = card.querySelector('.video-placeholder');
            const videoPlayBadge = card.querySelector('.video-play-badge');
            if (videoImg) {
                loadVideoThumbnail(item, videoImg, videoPlaceholder, videoPlayBadge);
            }
        } else if (item.name.toLowerCase().endsWith('.pdf') && !item.is_dir) {
            const pdfImg = card.querySelector('.pdf-thumb-img');
            const pdfPlaceholder = card.querySelector('.pdf-placeholder');
            if (pdfImg) {
                loadPdfThumbnail(item, pdfImg, pdfPlaceholder);
            }
        }

        // Desktop Click / Double Click interaction
        card.addEventListener('click', (e) => {
            if (e.detail === 1) {
                highlightSelected(card);
            }
        });
        card.addEventListener('dblclick', () => {
            if (item.is_dir) {
                loadPath(item.path);
            } else {
                openItemViewer(item);
            }
        });

        attachContextEvents(card, item);
        fileGridView.appendChild(card);
    });
}

function highlightSelected(el) {
    document.querySelectorAll('.item-row, .item-card').forEach(item => item.classList.remove('bg-blue-100/60', 'ring-2', 'ring-blue-500'));
    if (el.classList.contains('item-row')) {
        el.classList.add('bg-blue-100/60');
    } else {
        el.classList.add('ring-2', 'ring-blue-500');
    }
}

// ================= UNIVERSAL CONTEXT MENUS (DESKTOP & MOBILE) =================

function attachContextEvents(element, item) {
    // Desktop Right-Click
    element.addEventListener('contextmenu', (e) => {
        e.preventDefault();
        e.stopPropagation();
        openItemContextMenu(e.pageX, e.pageY, item);
    });

    // Mobile Touch Gesture Engine:
    // - Long-press (>= 500ms) -> opens mobile bottom-sheet menu
    // - Single tap -> highlights / selects item
    // - Double tap (< 300ms) -> opens folder / viewer modal
    let touchHoldTimer = null;
    let touchStartX = 0;
    let touchStartY = 0;
    let isLongPressTriggered = false;
    let movedFar = false;

    element.addEventListener('touchstart', (e) => {
        if (e.touches.length > 1) {
            clearTimeout(touchHoldTimer);
            return;
        }
        const touch = e.touches[0];
        touchStartX = touch.clientX;
        touchStartY = touch.clientY;
        isLongPressTriggered = false;
        movedFar = false;

        touchHoldTimer = setTimeout(() => {
            isLongPressTriggered = true;
            if (navigator.vibrate) navigator.vibrate(40);
            openMobileBottomSheet(item);
        }, 500);
    }, { passive: true });

    element.addEventListener('touchmove', (e) => {
        const touch = e.touches[0];
        if (Math.abs(touch.clientX - touchStartX) > 10 || Math.abs(touch.clientY - touchStartY) > 10) {
            movedFar = true;
            clearTimeout(touchHoldTimer);
        }
    }, { passive: true });

    element.addEventListener('touchend', (e) => {
        clearTimeout(touchHoldTimer);
        if (isLongPressTriggered || movedFar) {
            return;
        }

        const now = Date.now();
        const lastTap = element._lastTapTime || 0;
        const timeDiff = now - lastTap;

        if (timeDiff < 300 && timeDiff > 30) {
            // Double-tap detected (< 300ms threshold)
            element._lastTapTime = 0;
            if (item.is_dir) {
                loadPath(item.path);
            } else {
                openItemViewer(item);
            }
        } else {
            // Single-tap: select / highlight item
            element._lastTapTime = now;
            highlightSelected(element);
        }
    });

    element.addEventListener('touchcancel', () => {
        clearTimeout(touchHoldTimer);
    });
}

// Canvas Empty Space Context Menu
dropZone.addEventListener('contextmenu', (e) => {
    if (e.target.closest('.item-row') || e.target.closest('.item-card')) return;
    e.preventDefault();
    openWorkspaceContextMenu(e.pageX, e.pageY);
});

// Mobile long press on empty canvas
let wsTouchTimer = null;
dropZone.addEventListener('touchstart', (e) => {
    if (e.target.closest('.item-row') || e.target.closest('.item-card')) return;
    const touch = e.touches[0];
    const startX = touch.clientX;
    const startY = touch.clientY;

    wsTouchTimer = setTimeout(() => {
        if (navigator.vibrate) navigator.vibrate(40);
        openMobileWorkspaceSheet();
    }, 500);
}, { passive: true });

dropZone.addEventListener('touchmove', () => clearTimeout(wsTouchTimer), { passive: true });
dropZone.addEventListener('touchend', () => clearTimeout(wsTouchTimer));
dropZone.addEventListener('touchcancel', () => clearTimeout(wsTouchTimer));

function openItemContextMenu(x, y, item) {
    currentContextItem = item;
    closeAllMenus();

    // Check if editable
    const isEditable = isTextExtension(item.name);
    const ctxEdit = document.getElementById('ctx-item-edit');
    if (isEditable && !item.is_dir) {
        ctxEdit.classList.remove('hidden');
    } else {
        ctxEdit.classList.add('hidden');
    }

    const openLabel = document.getElementById('ctx-open-label');
    openLabel.innerText = item.is_dir ? 'Open Folder' : 'Open / Preview';

    // Position menu safely inside window viewport
    const menuWidth = 220;
    const menuHeight = 320;
    const posX = (x + menuWidth > window.innerWidth) ? (window.innerWidth - menuWidth - 10) : x;
    const posY = (y + menuHeight > window.innerHeight) ? (window.innerHeight - menuHeight - 10) : y;

    itemContext.style.left = `${posX}px`;
    itemContext.style.top = `${posY}px`;
    itemContext.classList.add('active');
    lucide.createIcons();
}

function openWorkspaceContextMenu(x, y) {
    currentContextItem = null;
    closeAllMenus();

    const pasteBtn = document.getElementById('ctx-ws-paste');
    if (clipboard.path) {
        pasteBtn.disabled = false;
        pasteBtn.classList.remove('text-slate-400');
        pasteBtn.classList.add('text-slate-700');
    } else {
        pasteBtn.disabled = true;
        pasteBtn.classList.add('text-slate-400');
        pasteBtn.classList.remove('text-slate-700');
    }

    const menuWidth = 200;
    const menuHeight = 220;
    const posX = (x + menuWidth > window.innerWidth) ? (window.innerWidth - menuWidth - 10) : x;
    const posY = (y + menuHeight > window.innerHeight) ? (window.innerHeight - menuHeight - 10) : y;

    wsContext.style.left = `${posX}px`;
    wsContext.style.top = `${posY}px`;
    wsContext.classList.add('active');
    lucide.createIcons();
}

function openMobileBottomSheet(item) {
    currentContextItem = item;
    closeAllMenus();

    sheetItemName.innerText = item.name;
    sheetItemSub.innerText = item.is_dir ? 'Directory' : formatBytes(item.size_bytes || item.size || 0);
    sheetItemIcon.innerHTML = `<i data-lucide="${getIconForFile(item)}" class="w-5 h-5 ${getIconColorForFile(item.name)}"></i>`;

    const isEditable = isTextExtension(item.name) && !item.is_dir;
    const isVideo = isVideoExtension(item.name) && !item.is_dir;
    const openTitle = item.is_dir ? 'Open Folder' : (isVideo ? 'Play Video' : 'Open / Preview');
    const openIcon = item.is_dir ? 'folder-open' : (isVideo ? 'play-circle' : 'external-link');

    let actions = `
        <button onclick="handleContextAction('open')" class="w-full text-left px-4 py-3 rounded-xl hover:bg-blue-50 flex items-center gap-3 active:bg-blue-100 font-semibold text-blue-700 bg-blue-50/70 border border-blue-100 mb-2">
            <i data-lucide="${openIcon}" class="w-5 h-5 text-blue-600"></i>
            <span>${openTitle}</span>
        </button>
    `;

    if (isEditable) {
        actions += `
            <button onclick="handleContextAction('edit')" class="w-full text-left px-4 py-3 rounded-xl hover:bg-slate-50 flex items-center gap-3 active:bg-slate-100">
                <i data-lucide="edit-3" class="w-5 h-5 text-emerald-600"></i> Edit in Text Editor
            </button>
        `;
    }

    if (!item.is_dir) {
        actions += `
            <button onclick="handleContextAction('download')" class="w-full text-left px-4 py-3 rounded-xl hover:bg-slate-50 flex items-center gap-3 active:bg-slate-100">
                <i data-lucide="download" class="w-5 h-5 text-slate-500"></i> Download
            </button>
        `;
    }

    actions += `
        <button onclick="handleContextAction('copy')" class="w-full text-left px-4 py-3 rounded-xl hover:bg-slate-50 flex items-center gap-3 active:bg-slate-100">
            <i data-lucide="copy" class="w-5 h-5 text-slate-500"></i> Copy
        </button>
        <button onclick="handleContextAction('cut')" class="w-full text-left px-4 py-3 rounded-xl hover:bg-slate-50 flex items-center gap-3 active:bg-slate-100">
            <i data-lucide="scissors" class="w-5 h-5 text-slate-500"></i> Cut
        </button>
        <button onclick="handleContextAction('rename')" class="w-full text-left px-4 py-3 rounded-xl hover:bg-slate-50 flex items-center gap-3 active:bg-slate-100">
            <i data-lucide="pen-line" class="w-5 h-5 text-slate-500"></i> Rename
        </button>
        <button onclick="handleContextAction('trash')" class="w-full text-left px-4 py-3 rounded-xl hover:bg-red-50 text-red-600 flex items-center gap-3 active:bg-red-100">
            <i data-lucide="trash-2" class="w-5 h-5"></i> Move to Trash
        </button>
        <button onclick="handleContextAction('delete')" class="w-full text-left px-4 py-3 rounded-xl hover:bg-red-50 text-red-700 font-semibold flex items-center gap-3 active:bg-red-100">
            <i data-lucide="x-circle" class="w-5 h-5"></i> Delete Permanently
        </button>
        <button onclick="handleContextAction('props')" class="w-full text-left px-4 py-3 rounded-xl hover:bg-slate-50 flex items-center gap-3 active:bg-slate-100">
            <i data-lucide="info" class="w-5 h-5 text-slate-400"></i> Properties
        </button>
    `;

    sheetActionsContainer.innerHTML = actions;
    mobileBottomSheet.classList.add('active');
    lucide.createIcons();
}

function openMobileWorkspaceSheet() {
    closeAllMenus();
    sheetItemName.innerText = 'Current Folder Actions';
    sheetItemSub.innerText = currentPath;
    sheetItemIcon.innerHTML = `<i data-lucide="folder" class="w-5 h-5 text-blue-600"></i>`;

    let actions = `
        <button onclick="fileUploadInput.click(); closeAllMenus();" class="w-full text-left px-4 py-3 rounded-xl hover:bg-slate-50 flex items-center gap-3 active:bg-slate-100 font-medium text-slate-800">
            <i data-lucide="upload" class="w-5 h-5 text-indigo-500"></i> Upload Files
        </button>
        <button onclick="showNewFolderPrompt(); closeAllMenus();" class="w-full text-left px-4 py-3 rounded-xl hover:bg-slate-50 flex items-center gap-3 active:bg-slate-100">
            <i data-lucide="folder-plus" class="w-5 h-5 text-blue-500"></i> New Folder
        </button>
        <button onclick="showNewFilePrompt(); closeAllMenus();" class="w-full text-left px-4 py-3 rounded-xl hover:bg-slate-50 flex items-center gap-3 active:bg-slate-100">
            <i data-lucide="file-plus" class="w-5 h-5 text-emerald-500"></i> New Text File (.txt)
        </button>
        <button onclick="handlePaste(); closeAllMenus();" class="w-full text-left px-4 py-3 rounded-xl hover:bg-slate-50 flex items-center gap-3 active:bg-slate-100 ${!clipboard.path ? 'opacity-40 pointer-events-none' : ''}">
            <i data-lucide="clipboard-paste" class="w-5 h-5 text-indigo-500"></i> Paste
        </button>
        <button onclick="showWorkspaceProps(); closeAllMenus();" class="w-full text-left px-4 py-3 rounded-xl hover:bg-slate-50 flex items-center gap-3 active:bg-slate-100">
            <i data-lucide="info" class="w-5 h-5 text-slate-400"></i> Folder Properties
        </button>
    `;

    sheetActionsContainer.innerHTML = actions;
    mobileBottomSheet.classList.add('active');
    lucide.createIcons();
}

function closeAllMenus() {
    wsContext.classList.remove('active');
    itemContext.classList.remove('active');
    mobileBottomSheet.classList.remove('active');
    newDropdown.classList.add('hidden');
}

document.addEventListener('click', (e) => {
    if (!e.target.closest('#workspace-context') && !e.target.closest('#item-context') && !e.target.closest('#btn-new-menu')) {
        closeAllMenus();
    }
});

sheetCancelBtn.addEventListener('click', closeAllMenus);

// ================= CONTEXT ACTIONS =================

function handleContextAction(action) {
    closeAllMenus();
    if (!currentContextItem) return;

    switch (action) {
        case 'open':
            if (currentContextItem.is_dir) {
                loadPath(currentContextItem.path);
            } else {
                openItemViewer(currentContextItem);
            }
            break;
        case 'edit':
            openTextEditor(currentContextItem);
            break;
        case 'download':
            downloadFile(currentContextItem);
            break;
        case 'copy':
            clipboard = { path: currentContextItem.path, operation: 'copy' };
            showToast(`Copied "${currentContextItem.name}" to clipboard`);
            renderView();
            break;
        case 'cut':
            clipboard = { path: currentContextItem.path, operation: 'cut' };
            showToast(`Cut "${currentContextItem.name}" to clipboard`);
            renderView();
            break;
        case 'rename':
            showPrompt('Rename Item', currentContextItem.name, async (newName) => {
                if (newName === currentContextItem.name) return;
                const parent = getParentPath(currentContextItem.path);
                const dest = joinPath(parent, newName);
                await fetchAPI('/fs/rename', { src: currentContextItem.path, dest });
                showToast(`Renamed to "${newName}"`, 'success');
                loadPath(currentPath, false);
            });
            break;
        case 'trash':
            trashTargetItem(currentContextItem);
            break;
        case 'delete':
            showPermanentDeleteConfirm(currentContextItem);
            break;
        case 'props':
            showItemProperties(currentContextItem);
            break;
    }
}

// Item context buttons
document.getElementById('ctx-item-open').addEventListener('click', () => handleContextAction('open'));
document.getElementById('ctx-item-edit').addEventListener('click', () => handleContextAction('edit'));
document.getElementById('ctx-item-download').addEventListener('click', () => handleContextAction('download'));
document.getElementById('ctx-item-copy').addEventListener('click', () => handleContextAction('copy'));
document.getElementById('ctx-item-cut').addEventListener('click', () => handleContextAction('cut'));
document.getElementById('ctx-item-rename').addEventListener('click', () => handleContextAction('rename'));
document.getElementById('ctx-item-trash').addEventListener('click', () => handleContextAction('trash'));
document.getElementById('ctx-item-delete').addEventListener('click', () => handleContextAction('delete'));
document.getElementById('ctx-item-props').addEventListener('click', () => handleContextAction('props'));

// Workspace context buttons
const ctxWsUpload = document.getElementById('ctx-ws-upload');
if (ctxWsUpload) {
    ctxWsUpload.addEventListener('click', () => { closeAllMenus(); fileUploadInput.click(); });
}
document.getElementById('ctx-ws-new-folder').addEventListener('click', () => { closeAllMenus(); showNewFolderPrompt(); });
document.getElementById('ctx-ws-new-file').addEventListener('click', () => { closeAllMenus(); showNewFilePrompt(); });
document.getElementById('ctx-ws-paste').addEventListener('click', () => { closeAllMenus(); handlePaste(); });
document.getElementById('ctx-ws-props').addEventListener('click', () => { closeAllMenus(); showWorkspaceProps(); });

// New Dropdown buttons
btnNewMenu.addEventListener('click', (e) => {
    e.stopPropagation();
    newDropdown.classList.toggle('hidden');
});
document.getElementById('dropdown-new-folder').addEventListener('click', () => { closeAllMenus(); showNewFolderPrompt(); });
document.getElementById('dropdown-new-file').addEventListener('click', () => { closeAllMenus(); showNewFilePrompt(); });
document.getElementById('dropdown-upload-files').addEventListener('click', () => { closeAllMenus(); fileUploadInput.click(); });

// ================= FILE CREATION & MANIPULATION =================

function showNewFolderPrompt() {
    showPrompt('Create New Folder', 'New Folder', async (name) => {
        const dest = joinPath(currentPath, name);
        await fetchAPI('/fs/new', { path: dest, type: 'directory' });
        showToast(`Created folder "${name}"`, 'success');
        loadPath(currentPath, false);
    });
}

function showNewFilePrompt() {
    showPrompt('Create Text File', 'document.txt', async (name) => {
        const dest = joinPath(currentPath, name);
        await fetchAPI('/fs/new', { path: dest, type: 'file', content: '' });
        showToast(`Created file "${name}"`, 'success');
        loadPath(currentPath, false);
    });
}

async function handlePaste() {
    if (!clipboard.path || !clipboard.operation) return;

    const baseName = clipboard.path.split('/').filter(p => p).pop();
    const dest = joinPath(currentPath, baseName);

    try {
        const endpoint = clipboard.operation === 'copy' ? '/fs/copy' : '/fs/cut';
        await fetchAPI(endpoint, { src: clipboard.path, dest });
        showToast(`${clipboard.operation === 'copy' ? 'Copied' : 'Moved'} to "${currentPath}"`, 'success');

        if (clipboard.operation === 'cut') {
            clipboard = { path: null, operation: null };
        }
        loadPath(currentPath, false);
    } catch (err) {
        showToast(err.message, 'error');
    }
}

async function trashTargetItem(item) {
    try {
        await fetchAPI('/fs/trash', { path: item.path });
        showToast(`"${item.name}" moved to Trash (30-day auto-purge)`, 'info');
        loadPath(currentPath, false);
        updateStorageStats();
    } catch (err) {
        showToast(err.message, 'error');
    }
}

function showPermanentDeleteConfirm(item) {
    deleteModal.classList.remove('hidden');
    deleteModal.classList.add('flex');

    confirmDeleteBtn.onclick = async () => {
        try {
            await fetchAPI(`/fs/permanent?path=${encodeURIComponent(item.path)}`, null, 'DELETE');
            closeModals();
            showToast(`"${item.name}" deleted permanently`, 'success');
            loadPath(currentPath, false);
            updateStorageStats();
        } catch (err) {
            showToast(err.message, 'error');
        }
    };
}

async function showItemProperties(item) {
    try {
        const props = await fetchAPI(`/fs/properties?path=${encodeURIComponent(item.path)}`, null, 'GET');
        renderPropertiesModal(props);
    } catch (err) {
        showToast('Failed to fetch properties', 'error');
    }
}

async function showWorkspaceProps() {
    try {
        const props = await fetchAPI(`/fs/properties?path=${encodeURIComponent(currentPath)}`, null, 'GET');
        renderPropertiesModal(props);
    } catch (err) {
        showToast('Failed to fetch directory properties', 'error');
    }
}

function renderPropertiesModal(props) {
    let html = `
        <div class="grid grid-cols-3 gap-2 py-1 border-b border-slate-100">
            <span class="font-semibold text-slate-500">Name:</span>
            <span class="col-span-2 text-slate-900 font-medium truncate">${escapeHTML(props.name)}</span>
        </div>
        <div class="grid grid-cols-3 gap-2 py-1 border-b border-slate-100">
            <span class="font-semibold text-slate-500">Location:</span>
            <span class="col-span-2 text-slate-900 font-mono text-[11px] truncate">${escapeHTML(props.path)}</span>
        </div>
        <div class="grid grid-cols-3 gap-2 py-1 border-b border-slate-100">
            <span class="font-semibold text-slate-500">Type:</span>
            <span class="col-span-2 text-slate-900">${props.is_dir ? 'Directory / Folder' : (props.mime_type || 'Unknown')}</span>
        </div>
        <div class="grid grid-cols-3 gap-2 py-1 border-b border-slate-100">
            <span class="font-semibold text-slate-500">Size:</span>
            <span class="col-span-2 text-slate-900 font-mono">${formatBytes(props.size_bytes || props.size || 0)} (${(props.size_bytes || props.size || 0).toLocaleString()} bytes)</span>
        </div>
        <div class="grid grid-cols-3 gap-2 py-1 border-b border-slate-100">
            <span class="font-semibold text-slate-500">Modified:</span>
            <span class="col-span-2 text-slate-900">${new Date(props.modified_at || props.modTime).toLocaleString()}</span>
        </div>
        <div class="grid grid-cols-3 gap-2 py-1 border-b border-slate-100">
            <span class="font-semibold text-slate-500">Created:</span>
            <span class="col-span-2 text-slate-900">${new Date(props.created_at || props.createTime).toLocaleString()}</span>
        </div>
        <div class="grid grid-cols-3 gap-2 py-1">
            <span class="font-semibold text-slate-500">Permissions:</span>
            <span class="col-span-2 text-slate-900 font-mono text-[11px]">${escapeHTML(props.permissions || '-rw-r--r--')}</span>
        </div>
    `;

    if (props.is_dir && props.item_count !== undefined) {
        html += `
            <div class="grid grid-cols-3 gap-2 py-1 border-t border-slate-100">
                <span class="font-semibold text-slate-500">Contents:</span>
                <span class="col-span-2 text-slate-900 font-medium">${props.item_count} direct item(s)</span>
            </div>
        `;
    }

    propsContent.innerHTML = html;
    propsModal.classList.remove('hidden');
    propsModal.classList.add('flex');
}

// ================= DRAG & DROP AND MULTIPART UPLOADS =================

fileUploadInput.addEventListener('change', (e) => {
    if (e.target.files && e.target.files.length > 0) {
        uploadFiles(e.target.files);
    }
    e.target.value = '';
});

// Window Drag & Drop Listeners
let dragCounter = 0;
window.addEventListener('dragenter', (e) => {
    e.preventDefault();
    dragCounter++;
    dragOverlay.classList.remove('hidden');
});

window.addEventListener('dragleave', (e) => {
    e.preventDefault();
    dragCounter--;
    if (dragCounter <= 0) {
        dragCounter = 0;
        dragOverlay.classList.add('hidden');
    }
});

window.addEventListener('dragover', (e) => e.preventDefault());

window.addEventListener('drop', (e) => {
    e.preventDefault();
    dragCounter = 0;
    dragOverlay.classList.add('hidden');
    if (e.dataTransfer && e.dataTransfer.files && e.dataTransfer.files.length > 0) {
        uploadFiles(e.dataTransfer.files);
    }
});

let uploadDrawerTimeout = null;

function hideUploadDrawer(delay = 0) {
    if (uploadDrawerTimeout) {
        clearTimeout(uploadDrawerTimeout);
        uploadDrawerTimeout = null;
    }
    if (delay > 0) {
        uploadDrawerTimeout = setTimeout(() => {
            uploadDrawer.classList.add('is-closing');
            setTimeout(() => {
                uploadDrawer.classList.add('hidden');
                uploadDrawer.classList.remove('is-closing');
            }, 220);
        }, delay);
    } else {
        uploadDrawer.classList.add('is-closing');
        setTimeout(() => {
            uploadDrawer.classList.add('hidden');
            uploadDrawer.classList.remove('is-closing');
        }, 220);
    }
}

function uploadFiles(fileList) {
    if (!fileList || fileList.length === 0) return;

    if (uploadDrawerTimeout) {
        clearTimeout(uploadDrawerTimeout);
        uploadDrawerTimeout = null;
    }

    const count = fileList.length;
    const formData = new FormData();
    formData.append('path', currentPath);

    let totalBytes = 0;
    for (let i = 0; i < count; i++) {
        formData.append('files', fileList[i]);
        // Forward client mtime timestamp to preserve original metadata
        formData.append('mtimes', fileList[i].lastModified || Date.now());
        totalBytes += fileList[i].size;
    }

    // STATE: STARTING / UPLOADING
    uploadDrawer.classList.remove('hidden', 'is-closing');

    // Header styling & icon
    if (uploadDrawerHeader) {
        uploadDrawerHeader.className = 'bg-slate-900 text-white px-4 py-2.5 sm:py-3 flex items-center justify-between transition-colors duration-200';
    }
    if (uploadIconContainer) {
        uploadIconContainer.innerHTML = '<i data-lucide="arrow-up-circle" class="w-4 h-4 text-blue-400 animate-pulse"></i>';
    }
    uploadHeaderTitle.innerText = `Uploading ${count} ${count === 1 ? 'file' : 'files'}...`;

    // Action button
    uploadCancelBtn.className = 'text-slate-400 hover:text-white active:text-slate-200 text-xs flex items-center gap-1 font-medium transition py-1 px-2.5 -mr-1 rounded-lg hover:bg-slate-800 active:bg-slate-700 shrink-0';
    uploadCancelBtn.title = 'Cancel upload';
    if (uploadCancelText) uploadCancelText.innerText = 'Cancel';
    if (uploadCancelIcon) uploadCancelIcon.setAttribute('data-lucide', 'x');

    // Content info
    const displayName = count === 1
        ? fileList[0].name
        : `${fileList[0].name} (+${count - 1} more)`;
    uploadFilename.innerText = displayName;
    uploadPercentage.innerText = '0%';
    uploadPercentage.className = 'font-bold text-blue-600 tabular-nums shrink-0';
    uploadProgressBar.className = 'bg-blue-600 h-full rounded-full transition-all duration-150';
    uploadProgressBar.style.width = '0%';
    uploadSpeed.innerText = 'Starting...';
    uploadSpeed.className = 'tabular-nums font-medium text-slate-500 truncate';
    uploadSizeInfo.innerText = `0 B of ${formatBytes(totalBytes)}`;

    lucide.createIcons();

    let startTime = Date.now();

    const xhr = new XMLHttpRequest();
    activeUploadXHR = xhr;

    xhr.upload.onprogress = (e) => {
        if (e.lengthComputable) {
            const percent = Math.min(100, Math.round((e.loaded / e.total) * 100));
            uploadPercentage.innerText = `${percent}%`;
            uploadProgressBar.style.width = `${percent}%`;

            const elapsedSec = (Date.now() - startTime) / 1000;
            if (elapsedSec > 0.3) {
                const speedBps = e.loaded / elapsedSec;
                uploadSpeed.innerText = `${formatBytes(speedBps)}/s`;
            }
            uploadSizeInfo.innerText = `${formatBytes(e.loaded)} of ${formatBytes(e.total)}`;
        }
    };

    xhr.onload = () => {
        activeUploadXHR = null;
        if (xhr.status >= 200 && xhr.status < 300) {
            // STATE: SUCCESS
            if (uploadDrawerHeader) {
                uploadDrawerHeader.className = 'bg-emerald-950 text-white px-4 py-2.5 sm:py-3 flex items-center justify-between transition-colors duration-200';
            }
            if (uploadIconContainer) {
                uploadIconContainer.innerHTML = '<i data-lucide="check-circle-2" class="w-4 h-4 text-emerald-400"></i>';
            }
            uploadHeaderTitle.innerText = 'Upload complete';

            uploadCancelBtn.className = 'text-emerald-300 hover:text-white active:text-emerald-200 text-xs flex items-center gap-1 font-medium transition py-1 px-2.5 -mr-1 rounded-lg hover:bg-emerald-900/60 active:bg-emerald-900 shrink-0';
            uploadCancelBtn.title = 'Dismiss';
            if (uploadCancelText) uploadCancelText.innerText = 'Done';
            if (uploadCancelIcon) uploadCancelIcon.setAttribute('data-lucide', 'check');

            uploadPercentage.innerText = '100%';
            uploadPercentage.className = 'font-bold text-emerald-600 tabular-nums shrink-0';
            uploadProgressBar.className = 'bg-emerald-500 h-full rounded-full transition-all duration-150';
            uploadProgressBar.style.width = '100%';

            uploadSpeed.innerText = 'Complete';
            uploadSpeed.className = 'tabular-nums font-medium text-emerald-600 truncate';
            uploadSizeInfo.innerText = `${count} ${count === 1 ? 'file' : 'files'} (${formatBytes(totalBytes)})`;

            lucide.createIcons();
            showToast(`Uploaded ${count} file(s) successfully`, 'success');

            hideUploadDrawer(2200);
            loadPath(currentPath, false);
            updateStorageStats();
        } else {
            // STATE: ERROR / SERVER REJECTION
            let errorMsg = 'Server error';
            try {
                const res = JSON.parse(xhr.responseText);
                if (res.error) errorMsg = res.error;
            } catch (_) {
                if (xhr.status === 413) {
                    errorMsg = 'File exceeds maximum upload limit';
                } else if (xhr.responseText) {
                    errorMsg = xhr.responseText.slice(0, 60);
                }
            }

            if (uploadDrawerHeader) {
                uploadDrawerHeader.className = 'bg-rose-950 text-white px-4 py-2.5 sm:py-3 flex items-center justify-between transition-colors duration-200';
            }
            if (uploadIconContainer) {
                uploadIconContainer.innerHTML = '<i data-lucide="alert-circle" class="w-4 h-4 text-rose-400"></i>';
            }
            uploadHeaderTitle.innerText = 'Upload failed';

            uploadCancelBtn.className = 'text-rose-300 hover:text-white active:text-rose-200 text-xs flex items-center gap-1 font-medium transition py-1 px-2.5 -mr-1 rounded-lg hover:bg-rose-900/60 active:bg-rose-900 shrink-0';
            uploadCancelBtn.title = 'Dismiss';
            if (uploadCancelText) uploadCancelText.innerText = 'Dismiss';
            if (uploadCancelIcon) uploadCancelIcon.setAttribute('data-lucide', 'x');

            uploadPercentage.innerText = 'Failed';
            uploadPercentage.className = 'font-bold text-rose-600 tabular-nums shrink-0';
            uploadProgressBar.className = 'bg-rose-500 h-full rounded-full transition-all duration-150';

            uploadSpeed.innerText = 'Error';
            uploadSpeed.className = 'tabular-nums font-medium text-rose-500 truncate';
            uploadSizeInfo.innerText = errorMsg;

            lucide.createIcons();
            showToast(`Upload failed: ${errorMsg}`, 'error');

            hideUploadDrawer(5000);
        }
    };

    xhr.onerror = () => {
        activeUploadXHR = null;
        if (uploadDrawerHeader) {
            uploadDrawerHeader.className = 'bg-rose-950 text-white px-4 py-2.5 sm:py-3 flex items-center justify-between transition-colors duration-200';
        }
        if (uploadIconContainer) {
            uploadIconContainer.innerHTML = '<i data-lucide="alert-circle" class="w-4 h-4 text-rose-400"></i>';
        }
        uploadHeaderTitle.innerText = 'Upload failed';

        uploadCancelBtn.className = 'text-rose-300 hover:text-white active:text-rose-200 text-xs flex items-center gap-1 font-medium transition py-1 px-2.5 -mr-1 rounded-lg hover:bg-rose-900/60 active:bg-rose-900 shrink-0';
        if (uploadCancelText) uploadCancelText.innerText = 'Dismiss';
        if (uploadCancelIcon) uploadCancelIcon.setAttribute('data-lucide', 'x');

        uploadPercentage.innerText = 'Error';
        uploadPercentage.className = 'font-bold text-rose-600 tabular-nums shrink-0';
        uploadProgressBar.className = 'bg-rose-500 h-full rounded-full transition-all duration-150';

        uploadSpeed.innerText = 'Network error';
        uploadSpeed.className = 'tabular-nums font-medium text-rose-500 truncate';
        uploadSizeInfo.innerText = 'Connection lost';

        lucide.createIcons();
        showToast('Network error during upload', 'error');
        hideUploadDrawer(5000);
    };

    xhr.onabort = () => {
        activeUploadXHR = null;
        if (uploadDrawerHeader) {
            uploadDrawerHeader.className = 'bg-slate-900 text-white px-4 py-2.5 sm:py-3 flex items-center justify-between transition-colors duration-200';
        }
        if (uploadIconContainer) {
            uploadIconContainer.innerHTML = '<i data-lucide="slash" class="w-4 h-4 text-amber-400"></i>';
        }
        uploadHeaderTitle.innerText = 'Upload cancelled';

        if (uploadCancelText) uploadCancelText.innerText = 'Dismiss';
        if (uploadCancelIcon) uploadCancelIcon.setAttribute('data-lucide', 'x');

        uploadPercentage.innerText = 'Cancelled';
        uploadPercentage.className = 'font-bold text-amber-500 tabular-nums shrink-0';
        uploadProgressBar.className = 'bg-amber-500 h-full rounded-full transition-all duration-150';

        uploadSpeed.innerText = 'Stopped';
        uploadSpeed.className = 'tabular-nums font-medium text-amber-500 truncate';
        uploadSizeInfo.innerText = 'Cancelled by user';

        lucide.createIcons();
        showToast('Upload cancelled by user', 'info');
        hideUploadDrawer(1500);
    };

    xhr.open('POST', `${API_BASE}/fs/upload`, true);
    xhr.send(formData);
}

uploadCancelBtn.addEventListener('click', () => {
    if (activeUploadXHR) {
        activeUploadXHR.abort();
    } else {
        hideUploadDrawer(0);
    }
});

// ================= TRASH BIN INSPECTOR =================

btnTrashView.addEventListener('click', openTrashInspector);

async function openTrashInspector() {
    try {
        const res = await fetch(`${API_BASE}/fs/trash`);
        if (!res.ok) throw new Error('Failed to load trash items');
        const items = await res.json();
        renderTrashList(items);
        trashModal.classList.remove('hidden');
        trashModal.classList.add('flex');
        lucide.createIcons();
    } catch (err) {
        showToast(err.message, 'error');
    }
}

function renderTrashList(items) {
    trashListContainer.innerHTML = '';

    if (!items || items.length === 0) {
        trashEmptyState.classList.remove('hidden');
        trashBadge.classList.add('hidden');
        return;
    }

    trashEmptyState.classList.add('hidden');
    trashBadge.classList.remove('hidden');

    items.forEach(item => {
        const now = Math.floor(Date.now() / 1000);
        const daysLeft = Math.max(0, Math.ceil((item.expires_at - now) / 86400));
        const delDate = new Date(item.deleted_at * 1000).toLocaleDateString();

        const el = document.createElement('div');
        el.className = 'flex items-center justify-between p-3.5 bg-slate-50 border border-slate-200 rounded-xl text-xs hover:border-slate-300 transition';
        el.innerHTML = `
            <div class="flex items-center gap-3 truncate max-w-md">
                <i data-lucide="${item.is_dir ? 'folder' : 'file'}" class="w-5 h-5 text-slate-500 flex-shrink-0"></i>
                <div class="truncate">
                    <p class="font-bold text-slate-800 truncate">${escapeHTML(item.name)}</p>
                    <p class="text-[11px] text-slate-400 truncate">Original: ${escapeHTML(item.original_path)} • ${formatBytes(item.size_bytes)}</p>
                </div>
            </div>
            <div class="flex items-center gap-3">
                <span class="text-[11px] font-medium text-amber-600 bg-amber-50 px-2 py-0.5 rounded-md border border-amber-200 whitespace-nowrap">Expires in ${daysLeft}d</span>
                <button onclick="restoreItem('${item.id}')" class="px-2.5 py-1.5 bg-blue-50 hover:bg-blue-100 text-blue-700 font-semibold rounded-lg transition" title="Restore to original location">
                    Restore
                </button>
                <button onclick="purgeTrashItem('${item.id}')" class="p-1.5 text-red-500 hover:bg-red-50 rounded-lg transition" title="Delete permanently">
                    <i data-lucide="trash-2" class="w-4 h-4"></i>
                </button>
            </div>
        `;
        trashListContainer.appendChild(el);
    });
}

window.restoreItem = async function(id) {
    try {
        await fetchAPI('/fs/trash/restore', { id });
        showToast('Item restored successfully', 'success');
        openTrashInspector();
        loadPath(currentPath, false);
        updateStorageStats();
    } catch (err) {
        showToast(err.message, 'error');
    }
};

window.purgeTrashItem = async function(id) {
    try {
        await fetchAPI(`/fs/trash?id=${encodeURIComponent(id)}`, null, 'DELETE');
        showToast('Item deleted permanently', 'success');
        openTrashInspector();
        updateStorageStats();
    } catch (err) {
        showToast(err.message, 'error');
    }
};

btnEmptyTrash.addEventListener('click', async () => {
    if (!confirm('Are you sure you want to permanently delete all items in trash?')) return;
    try {
        await fetchAPI('/fs/trash?all=true', null, 'DELETE');
        showToast('Trash emptied', 'success');
        openTrashInspector();
        updateStorageStats();
    } catch (err) {
        showToast(err.message, 'error');
    }
});

// ================= STORAGE STATS =================

async function updateStorageStats() {
    try {
        const res = await fetch(`${API_BASE}/fs/stats`);
        if (res.ok) {
            const data = await res.json();
            const formatted = formatBytes(data.total_bytes);
            storageStatsLabel.innerText = `${formatted} Used`;
            if (btnStorageStats) {
                btnStorageStats.title = `Storage Used: ${formatted} (${data.total_bytes.toLocaleString()} bytes) — Click to view statistics`;
            }
            if (data.trash_count > 0) {
                trashBadge.classList.remove('hidden');
            } else {
                trashBadge.classList.add('hidden');
            }
        }
    } catch (_) {}
}

btnStorageStats.addEventListener('click', async () => {
    try {
        const res = await fetch(`${API_BASE}/fs/stats`);
        const stats = await res.json();
        alert(`CloudVault Storage Statistics:\n\n` +
              `Total Storage Used: ${formatBytes(stats.total_bytes)}\n` +
              `Total Files: ${stats.file_count}\n` +
              `Total Directories: ${stats.dir_count}\n` +
              `Trashed Items: ${stats.trash_count}\n` +
              `Max Upload Limit: ${stats.max_upload_mb} MB`);
    } catch (_) {}
});

// ================= VIEWERS & MEDIA PLAYERS =================

let activeStreamId = null;

function cancelActiveFileStream() {
    if (!activeStreamId) return;
    const streamId = activeStreamId;
    activeStreamId = null;

    try {
        const url = `${API_BASE}/fs/abort-stream?stream_id=${encodeURIComponent(streamId)}`;
        if (navigator.sendBeacon) {
            navigator.sendBeacon(url);
        } else {
            fetch(url, { method: 'POST', keepalive: true }).catch(() => {});
        }
    } catch (_) {}
}

function getStreamUrl(filePath) {
    cancelActiveFileStream();
    activeStreamId = 'stream_' + Date.now() + '_' + Math.random().toString(36).substring(2, 9);
    return `${API_BASE}/fs/raw?path=${encodeURIComponent(filePath)}&stream_id=${encodeURIComponent(activeStreamId)}`;
}

function openItemViewer(item) {
    const ext = item.name.split('.').pop().toLowerCase();

    if (isImageExtension(item.name)) {
        openLightboxViewer(item);
    } else if (isVideoExtension(item.name)) {
        openVideoPlayer(item);
    } else if (isAudioExtension(item.name)) {
        openAudioPlayer(item);
    } else if (ext === 'pdf') {
        openPdfViewer(item);
    } else if (isTextExtension(item.name)) {
        openTextEditor(item);
    } else {
        downloadFile(item);
    }
}

function downloadFile(item) {
    const a = document.createElement('a');
    a.href = `${API_BASE}/fs/raw?path=${encodeURIComponent(item.path)}`;
    a.download = item.name;
    document.body.appendChild(a);
    a.click();
    document.body.removeChild(a);
}

// Lightbox
function openLightboxViewer(item) {
    imageSiblings = fileItems.filter(f => !f.is_dir && isImageExtension(f.name));
    currentImageIndex = imageSiblings.findIndex(f => f.path === item.path);
    if (currentImageIndex === -1) {
        imageSiblings = [item];
        currentImageIndex = 0;
    }
    updateLightbox();
    lightbox.classList.remove('hidden');
    lightbox.classList.add('flex');
}

function updateLightbox() {
    if (imageSiblings.length === 0) return;
    const cur = imageSiblings[currentImageIndex];
    lbTitle.innerText = cur.name;
    lbCounter.innerText = `${currentImageIndex + 1} of ${imageSiblings.length}`;
    lbRotation = 0;
    lbScale = 1.0;
    lbImg.style.transform = `scale(1) rotate(0deg)`;
    lbImg.src = getStreamUrl(cur.path);
}

function closeLightbox() {
    lightbox.classList.remove('flex');
    lightbox.classList.add('hidden');
    cancelActiveFileStream();
    if (lbImg) {
        lbImg.removeAttribute('src');
        lbImg.src = '';
    }
}

document.getElementById('lb-close').addEventListener('click', closeLightbox);
lightbox.addEventListener('click', (e) => {
    if (e.target === lightbox || e.target.id === 'lightbox') {
        closeLightbox();
    }
});

document.getElementById('lb-prev').addEventListener('click', () => {
    if (imageSiblings.length > 0) {
        currentImageIndex = (currentImageIndex - 1 + imageSiblings.length) % imageSiblings.length;
        updateLightbox();
    }
});

document.getElementById('lb-next').addEventListener('click', () => {
    if (imageSiblings.length > 0) {
        currentImageIndex = (currentImageIndex + 1) % imageSiblings.length;
        updateLightbox();
    }
});

document.getElementById('lb-rotate').addEventListener('click', () => {
    lbRotation = (lbRotation + 90) % 360;
    lbImg.style.transform = `scale(${lbScale}) rotate(${lbRotation}deg)`;
});

document.getElementById('lb-zoom-in').addEventListener('click', () => {
    lbScale = Math.min(3.0, lbScale + 0.25);
    lbImg.style.transform = `scale(${lbScale}) rotate(${lbRotation}deg)`;
});

document.getElementById('lb-zoom-out').addEventListener('click', () => {
    lbScale = Math.max(0.25, lbScale - 0.25);
    lbImg.style.transform = `scale(${lbScale}) rotate(${lbRotation}deg)`;
});

document.getElementById('lb-download').addEventListener('click', () => {
    if (imageSiblings[currentImageIndex]) {
        downloadFile(imageSiblings[currentImageIndex]);
    }
});

// Video Player Modal
function openVideoPlayer(item) {
    const streamUrl = getStreamUrl(item.path);
    mediaModalTitle.innerText = item.name;
    const mimeType = getVideoMimeType(item.name);
    mediaPlayerContainer.innerHTML = `
        <video controls autoplay playsinline preload="metadata" src="${streamUrl}" type="${mimeType}" class="w-full max-h-[75vh] rounded-b-2xl bg-black focus:outline-none">
            Your browser does not support HTML5 video streaming.
        </video>
    `;
    mediaModal.classList.remove('hidden');
    mediaModal.classList.add('flex');
}

function getVideoMimeType(name) {
    const ext = name.split('.').pop().toLowerCase();
    switch (ext) {
        case 'mp4':
        case 'm4v':
            return 'video/mp4';
        case 'webm':
            return 'video/webm';
        case 'mkv':
            return 'video/x-matroska';
        case 'mov':
            return 'video/quicktime';
        case 'ogg':
        case 'ogv':
            return 'video/ogg';
        case 'avi':
            return 'video/x-msvideo';
        default:
            return 'video/mp4';
    }
}

function openAudioPlayer(item) {
    const streamUrl = getStreamUrl(item.path);
    mediaModalTitle.innerText = item.name;
    mediaPlayerContainer.innerHTML = `
        <div class="p-8 w-full flex flex-col items-center justify-center">
            <i data-lucide="music" class="w-16 h-16 text-indigo-400 mb-4 animate-pulse"></i>
            <h4 class="text-white text-sm font-semibold mb-4">${escapeHTML(item.name)}</h4>
            <audio controls autoplay src="${streamUrl}" class="w-full max-w-lg">
                Your browser does not support audio playback.
            </audio>
        </div>
    `;
    lucide.createIcons();
    mediaModal.classList.remove('hidden');
    mediaModal.classList.add('flex');
}

function closeMediaModal() {
    mediaModal.classList.remove('flex');
    mediaModal.classList.add('hidden');

    cancelActiveFileStream();

    const mediaElements = mediaPlayerContainer.querySelectorAll('video, audio');
    mediaElements.forEach(el => {
        try {
            el.pause();
            el.currentTime = 0;
            el.querySelectorAll('source').forEach(s => {
                s.removeAttribute('src');
                s.src = '';
                s.remove();
            });
            el.removeAttribute('src');
            el.src = '';
            el.load();
            el.remove();
        } catch (_) {}
    });

    mediaPlayerContainer.innerHTML = '';
}

document.querySelectorAll('.close-media').forEach(btn => btn.addEventListener('click', closeMediaModal));
mediaModal.addEventListener('click', (e) => {
    if (e.target === mediaModal) {
        closeMediaModal();
    }
});

// ================= EMBEDDED PDF.JS VIEWER =================

let activePdfLoadingTask = null;

async function openPdfViewer(item) {
    const url = getStreamUrl(item.path);
    pdfTitle.innerText = item.name;
    pdfModal.classList.remove('hidden');
    pdfModal.classList.add('flex');

    pdfjsLib.GlobalWorkerOptions.workerSrc = 'https://cdnjs.cloudflare.com/ajax/libs/pdf.js/3.11.174/pdf.worker.min.js';

    try {
        if (activePdfLoadingTask) {
            try { activePdfLoadingTask.destroy(); } catch (_) {}
        }
        activePdfLoadingTask = pdfjsLib.getDocument(url);
        pdfDoc = await activePdfLoadingTask.promise;
        pdfPageCount.innerText = pdfDoc.numPages;
        pdfPageInput.max = pdfDoc.numPages;
        pdfPageNum = 1;
        pdfScale = 1.25;
        pdfZoomVal.innerText = `${Math.round(pdfScale * 100)}%`;
        renderPdfPage(pdfPageNum);
    } catch (err) {
        if (err && err.name !== 'RenderingCancelledException' && err.name !== 'AbortException') {
            showToast('Failed to load PDF document: ' + err.message, 'error');
        }
        closePdfViewer();
    }
}

function renderPdfPage(num) {
    pdfRendering = true;
    pdfDoc.getPage(num).then(page => {
        const viewport = page.getViewport({ scale: pdfScale });
        pdfCanvas.height = viewport.height;
        pdfCanvas.width = viewport.width;

        const ctx = pdfCanvas.getContext('2d');
        const renderContext = { canvasContext: ctx, viewport: viewport };
        const renderTask = page.render(renderContext);

        renderTask.promise.then(() => {
            pdfRendering = false;
            if (pdfPendingPage !== null) {
                renderPdfPage(pdfPendingPage);
                pdfPendingPage = null;
            }
        });
    });

    pdfPageInput.value = num;
}

function queuePdfPage(num) {
    if (pdfRendering) {
        pdfPendingPage = num;
    } else {
        renderPdfPage(num);
    }
}

document.getElementById('pdf-prev').addEventListener('click', () => {
    if (pdfPageNum <= 1) return;
    pdfPageNum--;
    queuePdfPage(pdfPageNum);
});

document.getElementById('pdf-next').addEventListener('click', () => {
    if (pdfDoc && pdfPageNum < pdfDoc.numPages) {
        pdfPageNum++;
        queuePdfPage(pdfPageNum);
    }
});

pdfPageInput.addEventListener('change', (e) => {
    const val = parseInt(e.target.value, 10);
    if (val >= 1 && pdfDoc && val <= pdfDoc.numPages) {
        pdfPageNum = val;
        queuePdfPage(pdfPageNum);
    }
});

document.getElementById('pdf-zoom-in').addEventListener('click', () => {
    pdfScale = Math.min(3.0, pdfScale + 0.25);
    pdfZoomVal.innerText = `${Math.round(pdfScale * 100)}%`;
    queuePdfPage(pdfPageNum);
});

document.getElementById('pdf-zoom-out').addEventListener('click', () => {
    pdfScale = Math.max(0.5, pdfScale - 0.25);
    pdfZoomVal.innerText = `${Math.round(pdfScale * 100)}%`;
    queuePdfPage(pdfPageNum);
});

document.getElementById('pdf-zoom-fit-w').addEventListener('click', () => {
    const containerWidth = document.getElementById('pdf-viewer-container').clientWidth - 48;
    if (pdfDoc) {
        pdfDoc.getPage(pdfPageNum).then(page => {
            const vp = page.getViewport({ scale: 1.0 });
            pdfScale = containerWidth / vp.width;
            pdfZoomVal.innerText = `${Math.round(pdfScale * 100)}%`;
            queuePdfPage(pdfPageNum);
        });
    }
});

// PDF In-Document Text Search
pdfSearchInput.addEventListener('input', async (e) => {
    const q = e.target.value.trim().toLowerCase();
    if (!q || !pdfDoc) {
        pdfSearchMatch.innerText = '0/0';
        pdfMatches = [];
        return;
    }

    pdfMatches = [];
    for (let p = 1; p <= pdfDoc.numPages; p++) {
        const page = await pdfDoc.getPage(p);
        const textContent = await page.getTextContent();
        const text = textContent.items.map(i => i.str).join(' ').toLowerCase();
        if (text.includes(q)) {
            pdfMatches.push(p);
        }
    }

    if (pdfMatches.length > 0) {
        pdfCurrentMatchIndex = 0;
        pdfSearchMatch.innerText = `1/${pdfMatches.length}`;
        pdfPageNum = pdfMatches[0];
        queuePdfPage(pdfPageNum);
    } else {
        pdfSearchMatch.innerText = '0/0';
    }
});

document.getElementById('pdf-search-next').addEventListener('click', () => {
    if (pdfMatches.length > 0) {
        pdfCurrentMatchIndex = (pdfCurrentMatchIndex + 1) % pdfMatches.length;
        pdfSearchMatch.innerText = `${pdfCurrentMatchIndex + 1}/${pdfMatches.length}`;
        pdfPageNum = pdfMatches[pdfCurrentMatchIndex];
        queuePdfPage(pdfPageNum);
    }
});

document.getElementById('pdf-search-prev').addEventListener('click', () => {
    if (pdfMatches.length > 0) {
        pdfCurrentMatchIndex = (pdfCurrentMatchIndex - 1 + pdfMatches.length) % pdfMatches.length;
        pdfSearchMatch.innerText = `${pdfCurrentMatchIndex + 1}/${pdfMatches.length}`;
        pdfPageNum = pdfMatches[pdfCurrentMatchIndex];
        queuePdfPage(pdfPageNum);
    }
});

function closePdfViewer() {
    pdfModal.classList.remove('flex');
    pdfModal.classList.add('hidden');
    cancelActiveFileStream();

    if (activePdfLoadingTask) {
        try {
            activePdfLoadingTask.destroy();
        } catch (_) {}
        activePdfLoadingTask = null;
    }
    if (pdfDoc) {
        try {
            pdfDoc.destroy();
        } catch (_) {}
        pdfDoc = null;
    }
    if (pdfCanvas) {
        const ctx = pdfCanvas.getContext('2d');
        if (ctx) ctx.clearRect(0, 0, pdfCanvas.width, pdfCanvas.height);
    }
}
document.querySelectorAll('.close-pdf').forEach(btn => btn.addEventListener('click', closePdfViewer));
pdfModal.addEventListener('click', (e) => {
    if (e.target === pdfModal) closePdfViewer();
});

// ================= TEXT / CODE EDITOR =================

let activeEditorAbortController = null;

async function openTextEditor(item) {
    currentEditingPath = item.path;
    editorFilename.innerText = item.name;
    editorStatus.innerText = 'Loading...';
    editorTextarea.value = '';

    editorModal.classList.remove('hidden');
    editorModal.classList.add('flex');

    if (activeEditorAbortController) {
        try { activeEditorAbortController.abort(); } catch (_) {}
    }
    activeEditorAbortController = new AbortController();

    try {
        const res = await fetch(`${API_BASE}/fs/content?path=${encodeURIComponent(item.path)}`, {
            signal: activeEditorAbortController.signal
        });
        if (!res.ok) throw new Error('Failed to read file content');
        const text = await res.text();
        editorTextarea.value = text;
        editorStatus.innerText = 'Ready';
        editorTextarea.focus();
    } catch (err) {
        if (err && err.name !== 'AbortError') {
            showToast(err.message, 'error');
            editorStatus.innerText = 'Error loading';
        }
    }
}

function closeTextEditor() {
    editorModal.classList.remove('flex');
    editorModal.classList.add('hidden');
    if (activeEditorAbortController) {
        try { activeEditorAbortController.abort(); } catch (_) {}
        activeEditorAbortController = null;
    }
    currentEditingPath = null;
    if (editorTextarea) editorTextarea.value = '';
}
document.querySelectorAll('.close-editor').forEach(btn => btn.addEventListener('click', closeTextEditor));
editorModal.addEventListener('click', (e) => {
    if (e.target === editorModal) closeTextEditor();
});

async function saveTextEditorContent() {
    if (!currentEditingPath) return;
    editorStatus.innerText = 'Saving...';
    editorSaveBtn.disabled = true;

    try {
        await fetchAPI('/fs/content', {
            path: currentEditingPath,
            content: editorTextarea.value
        });
        editorStatus.innerText = 'Saved!';
        showToast('File saved successfully', 'success');
        setTimeout(() => { editorStatus.innerText = 'Ready'; }, 2000);
        loadPath(currentPath, false);
    } catch (err) {
        editorStatus.innerText = 'Save failed';
        showToast(err.message, 'error');
    } finally {
        editorSaveBtn.disabled = false;
    }
}

editorSaveBtn.addEventListener('click', saveTextEditorContent);

editorWrapBtn.addEventListener('click', () => {
    isEditorWordWrap = !isEditorWordWrap;
    editorTextarea.style.whiteSpace = isEditorWordWrap ? 'pre-wrap' : 'pre';
    editorWrapBtn.innerText = `Wrap: ${isEditorWordWrap ? 'On' : 'Off'}`;
});

// Shortcut Ctrl+S / Cmd+S to save
window.addEventListener('keydown', (e) => {
    if ((e.ctrlKey || e.metaKey) && e.key === 's') {
        if (!editorModal.classList.contains('hidden')) {
            e.preventDefault();
            saveTextEditorContent();
        }
    }
    // Lightbox navigation
    if (!lightbox.classList.contains('hidden')) {
        if (e.key === 'ArrowLeft') document.getElementById('lb-prev').click();
        if (e.key === 'ArrowRight') document.getElementById('lb-next').click();
        if (e.key === 'Escape') document.getElementById('lb-close').click();
    }
});

// ================= SEARCH SYSTEM WITH DUAL MODE =================

searchModeToggle.addEventListener('click', () => {
    if (searchMode === 'file') {
        searchMode = 'dir';
        searchModeLabel.innerText = 'Folders';
        searchModeIcon.innerHTML = `<i data-lucide="folder" class="w-3 h-3 text-blue-600 inline"></i>`;
    } else {
        searchMode = 'file';
        searchModeLabel.innerText = 'Files';
        searchModeIcon.innerHTML = `<i data-lucide="file" class="w-3 h-3 text-blue-600 inline"></i>`;
    }
    lucide.createIcons();
    triggerSearch();
});

searchInput.addEventListener('input', (e) => {
    if (e.target.value.trim().length > 0) {
        btnSearchClear.classList.remove('hidden');
    } else {
        btnSearchClear.classList.add('hidden');
    }
    triggerSearch();
});

btnSearchClear.addEventListener('click', () => {
    searchInput.value = '';
    btnSearchClear.classList.add('hidden');
    triggerSearch();
});

function updateSearchRecursiveUI() {
    if (!searchRecursiveLabel) return;
    if (isSearchRecursive) {
        searchRecursiveLabel.classList.add('is-active');
    } else {
        searchRecursiveLabel.classList.remove('is-active');
    }
}

searchRecursiveCheckbox.addEventListener('change', async (e) => {
    isSearchRecursive = e.target.checked;
    updateSearchRecursiveUI();
    if (!isSearchRecursive && searchInput.value.trim()) {
        await loadPath(currentPath);
    }
    triggerSearch();
});

async function triggerSearch() {
    const query = searchInput.value.trim();

    if (isSearchRecursive && query) {
        try {
            itemsCountLabel.innerText = 'Searching...';
            const res = await fetch(`${API_BASE}/fs/search?query=${encodeURIComponent(query)}&mode=${searchMode}&path=${encodeURIComponent(currentPath)}&recursive=true`);
            if (res.ok) {
                const results = await res.json();
                fileItems = results || [];
                renderView();
            }
        } catch (_) {}
    } else if (isSearchRecursive && !query) {
        // Reset to normal listing
        loadPath(currentPath, false);
    } else {
        // Client-side instant filter
        renderView();
    }
}

// ================= VIEW TOGGLE & SORTING CONTROLS =================

btnViewList.addEventListener('click', () => {
    viewMode = 'list';
    btnViewList.classList.add('bg-white', 'text-slate-900', 'shadow-xs');
    btnViewList.classList.remove('text-slate-500');
    btnViewGrid.classList.remove('bg-white', 'text-slate-900', 'shadow-xs');
    btnViewGrid.classList.add('text-slate-500');
    renderView();
});

btnViewGrid.addEventListener('click', () => {
    viewMode = 'grid';
    btnViewGrid.classList.add('bg-white', 'text-slate-900', 'shadow-xs');
    btnViewGrid.classList.remove('text-slate-500');
    btnViewList.classList.remove('bg-white', 'text-slate-900', 'shadow-xs');
    btnViewList.classList.add('text-slate-500');
    renderView();
});

sortSelect.addEventListener('change', (e) => {
    currentSort.field = e.target.value;
    renderView();
});

btnSortDir.addEventListener('click', () => {
    currentSort.asc = !currentSort.asc;
    sortDirIcon.setAttribute('data-lucide', currentSort.asc ? 'arrow-up' : 'arrow-down');
    lucide.createIcons();
    renderView();
});

// Clickable column headers in list view
document.querySelectorAll('.sort-col').forEach(col => {
    col.addEventListener('click', () => {
        const field = col.dataset.sort;
        if (currentSort.field === field) {
            currentSort.asc = !currentSort.asc;
        } else {
            currentSort.field = field;
            currentSort.asc = true;
        }
        sortSelect.value = currentSort.field;
        sortDirIcon.setAttribute('data-lucide', currentSort.asc ? 'arrow-up' : 'arrow-down');
        lucide.createIcons();
        renderView();
    });
});

// ================= MODAL HELPERS & UTILITIES =================

function showPrompt(title, defaultVal, callback) {
    promptTitle.innerText = title;
    promptInput.value = defaultVal;
    promptModal.classList.remove('hidden');
    promptModal.classList.add('flex');
    promptInput.focus();
    promptInput.select();

    promptForm.onsubmit = (e) => {
        e.preventDefault();
        const val = promptInput.value.trim();
        if (val) {
            closeModals();
            callback(val);
        }
    };
}

function closeModals() {
    document.querySelectorAll('.fixed.z-\\[65\\]').forEach(m => {
        m.classList.remove('flex');
        m.classList.add('hidden');
    });
}

document.querySelectorAll('.close-modal').forEach(btn => {
    btn.addEventListener('click', closeModals);
});

async function fetchAPI(endpoint, body = null, method = 'POST') {
    const opts = { method, headers: {} };
    if (body) {
        opts.headers['Content-Type'] = 'application/json';
        opts.body = JSON.stringify(body);
    }
    const res = await fetch(`${API_BASE}${endpoint}`, opts);
    if (!res.ok) {
        let msg = 'Server error';
        try {
            const j = await res.json();
            if (j.error) msg = j.error;
        } catch (_) {
            msg = await res.text();
        }
        throw new Error(msg || `Request failed with status ${res.status}`);
    }
    const contentType = res.headers.get('content-type') || '';
    if (contentType.includes('application/json')) {
        return res.json();
    }
    return res.text();
}

function showToast(msg, type = 'info') {
    const container = document.getElementById('toast-container');
    const toast = document.createElement('div');
    const bgClass = type === 'error' ? 'bg-red-600' : (type === 'success' ? 'bg-emerald-600' : 'bg-slate-900');
    toast.className = `${bgClass} text-white text-xs font-semibold px-4 py-3 rounded-xl shadow-xl flex items-center gap-2 transition-all duration-300 pointer-events-auto transform translate-y-2 opacity-0`;
    
    let icon = 'info';
    if (type === 'success') icon = 'check-circle';
    if (type === 'error') icon = 'alert-circle';
    
    toast.innerHTML = `<i data-lucide="${icon}" class="w-4 h-4 flex-shrink-0"></i><span>${escapeHTML(msg)}</span>`;
    container.appendChild(toast);
    lucide.createIcons();

    setTimeout(() => {
        toast.classList.remove('translate-y-2', 'opacity-0');
    }, 10);

    setTimeout(() => {
        toast.classList.add('opacity-0', 'translate-y-2');
        setTimeout(() => toast.remove(), 300);
    }, 3200);
}

function formatBytes(bytes) {
    if (!bytes || bytes === 0) return '0 B';
    const k = 1024;
    const sizes = ['B', 'KB', 'MB', 'GB', 'TB'];
    const i = Math.floor(Math.log(bytes) / Math.log(k));
    return parseFloat((bytes / Math.pow(k, i)).toFixed(2)) + ' ' + sizes[i];
}

function escapeHTML(str) {
    if (!str) return '';
    return str.replace(/[&<>'"]/g, tag => ({
        '&': '&amp;',
        '<': '&lt;',
        '>': '&gt;',
        "'": '&#39;',
        '"': '&quot;'
    }[tag] || tag));
}

function joinPath(p1, p2) {
    if (p1.endsWith('/')) return p1 + p2;
    return p1 + '/' + p2;
}

function getParentPath(path) {
    const parts = path.split('/').filter(p => p.length > 0);
    parts.pop();
    return '/' + parts.join('/');
}

function isImageExtension(name) {
    const ext = name.split('.').pop().toLowerCase();
    return ['jpg', 'jpeg', 'png', 'gif', 'webp', 'svg'].includes(ext);
}

function isVideoExtension(name) {
    const ext = name.split('.').pop().toLowerCase();
    return ['mp4', 'webm', 'mkv', 'mov', 'ogg', 'ogv', 'm4v', 'avi'].includes(ext);
}

function isAudioExtension(name) {
    const ext = name.split('.').pop().toLowerCase();
    return ['mp3', 'wav', 'ogg', 'aac', 'flac', 'm4a'].includes(ext);
}

function isTextExtension(name) {
    const ext = name.split('.').pop().toLowerCase();
    return ['txt', 'md', 'json', 'log', 'js', 'py', 'sh', 'css', 'html', 'go', 'yml', 'yaml', 'xml', 'csv', 'sql'].includes(ext);
}

function getIconForFile(item) {
    if (item.is_dir) return 'folder';
    const ext = item.name.split('.').pop().toLowerCase();
    if (isImageExtension(item.name)) return 'image';
    if (isVideoExtension(item.name)) return 'film';
    if (isAudioExtension(item.name)) return 'music';
    if (ext === 'pdf') return 'file-text';
    if (['zip', 'tar', 'gz', 'rar', '7z'].includes(ext)) return 'archive';
    if (['js', 'py', 'go', 'html', 'css', 'json', 'sql', 'sh'].includes(ext)) return 'file-code';
    if (['txt', 'md', 'log'].includes(ext)) return 'file-edit';
    return 'file';
}

function getIconColorForFile(name) {
    const ext = name.split('.').pop().toLowerCase();
    if (isImageExtension(name)) return 'text-purple-500';
    if (isVideoExtension(name)) return 'text-rose-500';
    if (isAudioExtension(name)) return 'text-amber-500';
    if (ext === 'pdf') return 'text-red-500';
    if (['zip', 'tar', 'gz', 'rar', '7z'].includes(ext)) return 'text-yellow-600';
    if (['js', 'py', 'go', 'html', 'css', 'json'].includes(ext)) return 'text-emerald-500';
    return 'text-slate-500';
}

function closeAllFileViewers() {
    if (!lightbox.classList.contains('hidden')) closeLightbox();
    if (!mediaModal.classList.contains('hidden')) closeMediaModal();
    if (!pdfModal.classList.contains('hidden')) closePdfViewer();
    if (!editorModal.classList.contains('hidden')) closeTextEditor();
}

function initEventListeners() {
    // Keyboard Escape to dismiss modals
    window.addEventListener('keydown', (e) => {
        if (e.key === 'Escape') {
            closeModals();
            closeAllMenus();
            closeAllFileViewers();
        }

        // F5 or Ctrl+R / Cmd+R to soft-refresh current directory when inside app
        if (e.key === 'F5' || ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === 'r')) {
            if (!appLayout.classList.contains('hidden') && loginOverlay.classList.contains('hidden')) {
                e.preventDefault();
                refreshCurrentDirectory();
            }
        }

        // Alt + ArrowUp to cd .. (Parent directory)
        if (e.altKey && e.key === 'ArrowUp') {
            if (!appLayout.classList.contains('hidden') && loginOverlay.classList.contains('hidden')) {
                const activeTag = document.activeElement ? document.activeElement.tagName.toLowerCase() : '';
                if (activeTag !== 'input' && activeTag !== 'textarea') {
                    e.preventDefault();
                    if (btnBack && !btnBack.disabled) {
                        btnBack.click();
                    }
                }
            }
        }
    });

    window.addEventListener('pagehide', closeAllFileViewers);
    window.addEventListener('beforeunload', closeAllFileViewers);
}
