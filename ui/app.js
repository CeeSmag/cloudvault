// app.js

const API_BASE = '/api';
const FILES_BASE = '/files';
let currentPath = '/';
let history = ['/'];
let historyIndex = 0;
let files = [];
let clipboard = { path: null, operation: null }; // operation: 'copy' or 'cut'
let currentSort = { field: 'name', asc: true };

// DOM Elements
const loginOverlay = document.getElementById('login-overlay');
const appLayout = document.getElementById('app-layout');
const fileList = document.getElementById('file-list');
const breadcrumbs = document.getElementById('breadcrumbs');
const searchInput = document.getElementById('search-input');
const searchMode = document.getElementById('search-mode');
const sortBtns = document.querySelectorAll('.sort-btn');
let currentContextItem = null;

// Initialization
document.addEventListener('DOMContentLoaded', () => {
    checkAuth();
    setupEventListeners();
});

// Auth
function checkAuth() {
    fetch(`${API_BASE}/fs?path=/`)
        .then(res => {
            if (res.status === 401) {
                loginOverlay.classList.remove('hidden');
                appLayout.classList.add('hidden');
            } else if (res.ok) {
                loginOverlay.classList.add('hidden');
                appLayout.classList.remove('hidden');
                loadPath('/');
            }
        });
}

document.getElementById('login-form').addEventListener('submit', (e) => {
    e.preventDefault();
    const password = document.getElementById('password-input').value;
    fetch(`${API_BASE}/login`, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ password })
    }).then(res => {
        if (res.ok) {
            loginOverlay.classList.add('hidden');
            appLayout.classList.remove('hidden');
            loadPath('/');
        } else {
            document.getElementById('login-error').classList.remove('hidden');
        }
    });
});

// File System Operations
async function loadPath(path, addToHistory = true) {
    try {
        const res = await fetch(`${API_BASE}/fs?path=${encodeURIComponent(path)}`);
        if (!res.ok) throw new Error('Failed to load directory');
        const data = await res.json();
        
        currentPath = path;
        files = data || [];
        
        if (addToHistory) {
            history = history.slice(0, historyIndex + 1);
            history.push(path);
            historyIndex++;
        }
        
        updateBreadcrumbs();
        renderFiles();
        updateNavButtons();
    } catch (e) {
        showToast(e.message, 'error');
    }
}

function renderFiles() {
    fileList.innerHTML = '';
    const query = searchInput.value.toLowerCase();
    const mode = searchMode.value;
    
    let filtered = files.filter(f => {
        if (!query) return true;
        if (mode === 'name' && f.name.toLowerCase().includes(query)) return true;
        if (mode === 'dir' && f.isDir && f.name.toLowerCase().includes(query)) return true;
        return false;
    });

    // Sorting
    filtered.sort((a, b) => {
        let valA, valB;
        switch(currentSort.field) {
            case 'name': valA = a.name.toLowerCase(); valB = b.name.toLowerCase(); break;
            case 'date': valA = a.modTime; valB = b.modTime; break;
            case 'size': valA = a.size; valB = b.size; break;
            case 'type': valA = a.isDir ? '0' : a.name.split('.').pop(); valB = b.isDir ? '0' : b.name.split('.').pop(); break;
        }
        
        if (valA < valB) return currentSort.asc ? -1 : 1;
        if (valA > valB) return currentSort.asc ? 1 : -1;
        return 0;
    });
    
    // Always put dirs first if sorted by name and asc
    if (currentSort.field === 'name' && currentSort.asc) {
        filtered.sort((a, b) => (a.isDir === b.isDir) ? 0 : a.isDir ? -1 : 1);
    }

    if (filtered.length === 0) {
        fileList.innerHTML = `<div class="p-8 text-center text-gray-500">No files found.</div>`;
        return;
    }

    filtered.forEach(f => {
        const icon = f.isDir ? 'folder' : getFileIcon(f.name);
        const iconColor = f.isDir ? 'text-blue-500' : 'text-gray-500';
        const sizeStr = f.isDir ? '--' : formatSize(f.size);
        const dateStr = new Date(f.modTime).toLocaleString();
        const typeStr = f.isDir ? 'Directory' : (f.name.split('.').pop().toUpperCase() + ' File');
        
        const isCut = clipboard.operation === 'cut' && clipboard.path === joinPath(currentPath, f.name);
        const opacityClass = isCut ? 'opacity-50' : '';

        const el = document.createElement('div');
        el.className = `item-row grid grid-cols-12 gap-4 p-3 border-b border-gray-100 hover:bg-blue-50 cursor-pointer items-center text-sm ${opacityClass}`;
        el.dataset.name = f.name;
        el.dataset.isdir = f.isDir;
        el.dataset.path = joinPath(currentPath, f.name);
        
        el.innerHTML = `
            <div class="col-span-6 sm:col-span-5 flex items-center gap-3 truncate">
                <i data-lucide="${icon}" class="w-5 h-5 flex-shrink-0 ${iconColor}"></i>
                <span class="truncate">${f.name}</span>
            </div>
            <div class="hidden sm:block col-span-3 text-gray-500 truncate">${dateStr}</div>
            <div class="col-span-3 sm:col-span-2 text-gray-500">${sizeStr}</div>
            <div class="col-span-3 sm:col-span-2 text-gray-500 truncate">${typeStr}</div>
        `;
        
        // Clicks
        el.addEventListener('click', (e) => {
            if (f.isDir) {
                loadPath(joinPath(currentPath, f.name));
            } else {
                openFile(f);
            }
        });
        
        // Context menu
        el.addEventListener('contextmenu', (e) => {
            e.preventDefault();
            e.stopPropagation();
            showItemContext(e, el.dataset);
        });
        
        // Mobile long press
        let pressTimer;
        el.addEventListener('touchstart', (e) => {
            pressTimer = window.setTimeout(() => {
                showItemContext(e.touches[0], el.dataset);
            }, 500);
        });
        el.addEventListener('touchend', () => clearTimeout(pressTimer));
        el.addEventListener('touchmove', () => clearTimeout(pressTimer));

        fileList.appendChild(el);
    });
    
    lucide.createIcons();
}

function updateBreadcrumbs() {
    const parts = currentPath.split('/').filter(p => p);
    let html = `<span class="cursor-pointer hover:text-blue-600 hover:underline" onclick="loadPath('/')">Home</span>`;
    
    let acc = '';
    parts.forEach((p, i) => {
        acc += '/' + p;
        html += ` <span class="mx-1 text-gray-400">/</span> <span class="cursor-pointer hover:text-blue-600 hover:underline" onclick="loadPath('${acc}')">${p}</span>`;
    });
    
    breadcrumbs.innerHTML = html;
}

function updateNavButtons() {
    document.getElementById('btn-back').disabled = historyIndex <= 0;
    document.getElementById('btn-forward').disabled = historyIndex >= history.length - 1;
}

// Event Listeners
function setupEventListeners() {
    document.getElementById('btn-back').addEventListener('click', () => {
        if (historyIndex > 0) {
            historyIndex--;
            loadPath(history[historyIndex], false);
        }
    });
    
    document.getElementById('btn-forward').addEventListener('click', () => {
        if (historyIndex < history.length - 1) {
            historyIndex++;
            loadPath(history[historyIndex], false);
        }
    });

    searchInput.addEventListener('input', renderFiles);
    searchMode.addEventListener('change', renderFiles);

    // Sorting
    sortBtns.forEach(btn => {
        btn.addEventListener('click', () => {
            const field = btn.dataset.sort;
            if (currentSort.field === field) {
                currentSort.asc = !currentSort.asc;
            } else {
                currentSort.field = field;
                currentSort.asc = true;
            }
            renderFiles();
        });
    });

    // Context Menus
    const wsMenu = document.getElementById('workspace-context');
    const itemMenu = document.getElementById('item-context');

    document.addEventListener('click', () => {
        wsMenu.classList.remove('active');
        itemMenu.classList.remove('active');
    });

    document.getElementById('drop-zone').addEventListener('contextmenu', (e) => {
        if (e.target.closest('.item-row')) return; // Handled by item
        e.preventDefault();
        wsMenu.style.left = `${e.pageX}px`;
        wsMenu.style.top = `${e.pageY}px`;
        wsMenu.classList.add('active');
        itemMenu.classList.remove('active');
        
        const pasteBtn = document.getElementById('ctx-paste');
        if (clipboard.path) {
            pasteBtn.disabled = false;
            pasteBtn.classList.remove('text-gray-400');
        } else {
            pasteBtn.disabled = true;
            pasteBtn.classList.add('text-gray-400');
        }
    });

    // Context menu actions
    document.getElementById('ctx-new-dir').addEventListener('click', () => showPrompt('New Folder Name', '', async (name) => {
        await fetchAPI('/fs/mkdir', { path: joinPath(currentPath, name) });
        loadPath(currentPath, false);
    }));

    document.getElementById('ctx-new-file').addEventListener('click', () => showPrompt('New Text File Name', 'newfile.txt', async (name) => {
        const formData = new FormData();
        const blob = new Blob([''], { type: 'text/plain' });
        formData.append('files', blob, name);
        formData.append('path', currentPath);
        await fetch(`${API_BASE}/fs/upload`, { method: 'POST', body: formData });
        loadPath(currentPath, false);
    }));

    document.getElementById('ctx-paste').addEventListener('click', async () => {
        if (!clipboard.path) return;
        await fetchAPI(`/fs/${clipboard.operation}`, { 
            src: clipboard.path, 
            dest: joinPath(currentPath, clipboard.path.split('/').pop())
        });
        if (clipboard.operation === 'cut') {
            clipboard = { path: null, operation: null };
        }
        loadPath(currentPath, false);
    });

    document.getElementById('ctx-ws-props').addEventListener('click', async () => {
        const props = await fetchAPI(`/fs/properties?path=${encodeURIComponent(currentPath)}`, null, 'GET');
        showProperties(props);
    });

    // Item Context Actions
    document.getElementById('ctx-open').addEventListener('click', () => {
        if (currentContextItem.isdir === 'true') {
            loadPath(currentContextItem.path);
        } else {
            openFile({ name: currentContextItem.name, isDir: false });
        }
    });

    document.getElementById('ctx-rename').addEventListener('click', () => {
        showPrompt('Rename', currentContextItem.name, async (newName) => {
            await fetchAPI('/fs/rename', { 
                src: currentContextItem.path, 
                dest: joinPath(currentPath, newName)
            });
            loadPath(currentPath, false);
        });
    });

    document.getElementById('ctx-copy').addEventListener('click', () => {
        clipboard = { path: currentContextItem.path, operation: 'copy' };
        showToast('Copied to clipboard');
        renderFiles();
    });

    document.getElementById('ctx-cut').addEventListener('click', () => {
        clipboard = { path: currentContextItem.path, operation: 'cut' };
        showToast('Cut to clipboard');
        renderFiles();
    });

    document.getElementById('ctx-trash').addEventListener('click', async () => {
        await fetchAPI('/fs/trash', { path: currentContextItem.path });
        showToast('Moved to trash');
        loadPath(currentPath, false);
    });

    document.getElementById('ctx-delete').addEventListener('click', () => {
        document.getElementById('delete-modal').classList.remove('hidden');
        document.getElementById('delete-modal').classList.add('flex');
        
        document.getElementById('confirm-delete-btn').onclick = async () => {
            await fetchAPI('/fs/delete', { path: currentContextItem.path });
            closeModals();
            showToast('Deleted permanently');
            loadPath(currentPath, false);
        };
    });

    document.getElementById('ctx-props').addEventListener('click', async () => {
        const props = await fetchAPI(`/fs/properties?path=${encodeURIComponent(currentContextItem.path)}`, null, 'GET');
        showProperties(props);
    });

    // Modals close
    document.querySelectorAll('.close-modal').forEach(btn => {
        btn.addEventListener('click', closeModals);
    });

    // Upload
    const fileInput = document.getElementById('file-upload-input');
    document.getElementById('btn-upload').addEventListener('click', () => fileInput.click());
    fileInput.addEventListener('change', (e) => handleUpload(e.target.files));

    // Drag & Drop
    const dropZone = document.getElementById('drop-zone');
    const dragOverlay = document.getElementById('drag-overlay');

    dropZone.addEventListener('dragover', (e) => {
        e.preventDefault();
        dragOverlay.classList.remove('hidden');
    });
    dropZone.addEventListener('dragleave', (e) => {
        e.preventDefault();
        if (e.relatedTarget && e.relatedTarget.closest('#drag-overlay')) return;
        dragOverlay.classList.add('hidden');
    });
    dropZone.addEventListener('drop', (e) => {
        e.preventDefault();
        dragOverlay.classList.add('hidden');
        if (e.dataTransfer.files.length) {
            handleUpload(e.dataTransfer.files);
        }
    });
    
    // Viewers closing
    document.getElementById('lb-close').addEventListener('click', closeLightbox);
    document.querySelector('.close-media').addEventListener('click', closeMedia);
    document.querySelector('.close-pdf').addEventListener('click', closePdf);
}

// Helpers
function showItemContext(e, dataset) {
    currentContextItem = dataset;
    const menu = document.getElementById('item-context');
    menu.style.left = `${e.pageX || e.clientX}px`;
    menu.style.top = `${e.pageY || e.clientY}px`;
    menu.classList.add('active');
    document.getElementById('workspace-context').classList.remove('active');
}

function closeModals() {
    document.querySelectorAll('.fixed.z-50').forEach(m => {
        if(m.id !== 'login-overlay') {
            m.classList.add('hidden');
            m.classList.remove('flex');
        }
    });
}

function showPrompt(title, defaultVal, callback) {
    const modal = document.getElementById('prompt-modal');
    document.getElementById('prompt-title').innerText = title;
    const input = document.getElementById('prompt-input');
    input.value = defaultVal;
    modal.classList.remove('hidden');
    modal.classList.add('flex');
    input.focus();
    input.select();

    const submitBtn = document.getElementById('prompt-submit-btn');
    submitBtn.onclick = () => {
        if (input.value.trim()) {
            callback(input.value.trim());
            closeModals();
        }
    };
}

function showProperties(props) {
    const modal = document.getElementById('props-modal');
    const content = document.getElementById('props-content');
    
    let html = `
        <div class="grid grid-cols-3 gap-2">
            <div class="font-semibold text-gray-600">Name:</div><div class="col-span-2 truncate">${props.name}</div>
            <div class="font-semibold text-gray-600">Type:</div><div class="col-span-2">${props.isDir ? 'Directory' : props.mimeType || 'Unknown'}</div>
            <div class="font-semibold text-gray-600">Path:</div><div class="col-span-2 truncate">${props.path}</div>
            <div class="font-semibold text-gray-600">Size:</div><div class="col-span-2">${formatSize(props.size)}</div>
            <div class="font-semibold text-gray-600">Created:</div><div class="col-span-2">${new Date(props.createTime).toLocaleString()}</div>
            <div class="font-semibold text-gray-600">Modified:</div><div class="col-span-2">${new Date(props.modTime).toLocaleString()}</div>
            <div class="font-semibold text-gray-600">Permissions:</div><div class="col-span-2">${props.permissions}</div>
        </div>
    `;
    if (props.isDir && props.itemCount !== undefined) {
         html += `<div class="grid grid-cols-3 gap-2 mt-2"><div class="font-semibold text-gray-600">Items:</div><div class="col-span-2">${props.itemCount}</div></div>`;
    }
    content.innerHTML = html;
    modal.classList.remove('hidden');
    modal.classList.add('flex');
}

async function handleUpload(fileList) {
    const formData = new FormData();
    for (let i = 0; i < fileList.length; i++) {
        formData.append('files', fileList[i]);
        formData.append('mtimes', fileList[i].lastModified); // pass mtime for each file
    }
    formData.append('path', currentPath);
    
    // Add client mtime if possible, we can send as header or just standard multipart
    
    showToast(`Uploading ${fileList.length} file(s)...`);
    try {
        const res = await fetch(`${API_BASE}/fs/upload`, { method: 'POST', body: formData });
        if (!res.ok) throw new Error('Upload failed');
        showToast('Upload complete');
        loadPath(currentPath, false);
    } catch(e) {
        showToast(e.message, 'error');
    }
}

async function fetchAPI(endpoint, body, method = 'POST') {
    const opts = { method, headers: {} };
    if (body) {
        opts.headers['Content-Type'] = 'application/json';
        opts.body = JSON.stringify(body);
    }
    const res = await fetch(`${API_BASE}${endpoint}`, opts);
    if (!res.ok) {
        const txt = await res.text();
        showToast(txt || 'Error', 'error');
        throw new Error(txt);
    }
    if (res.headers.get('content-type')?.includes('application/json')) {
        return res.json();
    }
    return res.text();
}

function showToast(msg, type = 'info') {
    const container = document.getElementById('toast-container');
    const toast = document.createElement('div');
    toast.className = `px-4 py-2 rounded shadow text-white text-sm transition-opacity duration-300 ${type === 'error' ? 'bg-red-500' : 'bg-gray-800'}`;
    toast.innerText = msg;
    container.appendChild(toast);
    setTimeout(() => {
        toast.style.opacity = '0';
        setTimeout(() => toast.remove(), 300);
    }, 3000);
}

function joinPath(p1, p2) {
    if (p1.endsWith('/')) return p1 + p2;
    return p1 + '/' + p2;
}

function formatSize(bytes) {
    if (bytes === 0) return '0 B';
    const k = 1024;
    const sizes = ['B', 'KB', 'MB', 'GB', 'TB'];
    const i = Math.floor(Math.log(bytes) / Math.log(k));
    return parseFloat((bytes / Math.pow(k, i)).toFixed(2)) + ' ' + sizes[i];
}

function getFileIcon(name) {
    const ext = name.split('.').pop().toLowerCase();
    if (['jpg','jpeg','png','gif','webp','svg'].includes(ext)) return 'image';
    if (['mp4','webm','mkv','avi'].includes(ext)) return 'video';
    if (['mp3','wav','ogg'].includes(ext)) return 'music';
    if (['pdf'].includes(ext)) return 'file-text';
    if (['zip','rar','tar','gz'].includes(ext)) return 'archive';
    if (['txt','md','csv'].includes(ext)) return 'file-type';
    if (['js','go','html','css','json'].includes(ext)) return 'file-code';
    return 'file';
}

// ================= Viewers =================

function openFile(file) {
    const ext = file.name.split('.').pop().toLowerCase();
    const url = `${FILES_BASE}${joinPath(currentPath, file.name)}`;
    
    if (['jpg','jpeg','png','gif','webp','svg'].includes(ext)) {
        openLightbox(url, file.name);
    } else if (['mp4','webm','mkv'].includes(ext)) {
        openMedia(url, 'video');
    } else if (['mp3','wav','ogg'].includes(ext)) {
        openMedia(url, 'audio');
    } else if (ext === 'pdf') {
        openPdf(url, file.name);
    } else {
        // Download
        const a = document.createElement('a');
        a.href = url;
        a.download = file.name;
        a.click();
    }
}

// Lightbox
let lbRotation = 0;
let currentImageIndex = 0;
let imageSiblings = [];

function openLightbox(url, name) {
    const lb = document.getElementById('lightbox');
    const img = document.getElementById('lb-img');
    document.getElementById('lb-title').innerText = name;
    img.src = url;
    lbRotation = 0;
    img.style.transform = `rotate(0deg)`;
    lb.classList.remove('hidden');
    lb.classList.add('flex');
    
    // Find siblings
    imageSiblings = files.filter(f => !f.isDir && ['jpg','jpeg','png','gif','webp','svg'].includes(f.name.split('.').pop().toLowerCase()));
    currentImageIndex = imageSiblings.findIndex(f => f.name === name);
}

function closeLightbox() {
    document.getElementById('lightbox').classList.remove('flex');
    document.getElementById('lightbox').classList.add('hidden');
    document.getElementById('lb-img').src = '';
}

document.getElementById('lb-rotate').addEventListener('click', () => {
    lbRotation = (lbRotation + 90) % 360;
    document.getElementById('lb-img').style.transform = `rotate(${lbRotation}deg)`;
});

document.getElementById('lb-prev').addEventListener('click', () => {
    if (imageSiblings.length > 0) {
        currentImageIndex = (currentImageIndex - 1 + imageSiblings.length) % imageSiblings.length;
        const f = imageSiblings[currentImageIndex];
        const url = `${FILES_BASE}${joinPath(currentPath, f.name)}`;
        openLightbox(url, f.name);
    }
});

document.getElementById('lb-next').addEventListener('click', () => {
    if (imageSiblings.length > 0) {
        currentImageIndex = (currentImageIndex + 1) % imageSiblings.length;
        const f = imageSiblings[currentImageIndex];
        const url = `${FILES_BASE}${joinPath(currentPath, f.name)}`;
        openLightbox(url, f.name);
    }
});

// Media
function openMedia(url, type) {
    const modal = document.getElementById('media-modal');
    const container = document.getElementById('media-container');
    container.innerHTML = '';
    
    let el;
    if (type === 'video') {
        el = document.createElement('video');
        el.controls = true;
        el.autoplay = true;
        el.className = 'max-w-full max-h-[80vh] bg-black';
    } else {
        el = document.createElement('audio');
        el.controls = true;
        el.autoplay = true;
        el.className = 'w-full';
    }
    el.src = url;
    container.appendChild(el);
    
    modal.classList.remove('hidden');
    modal.classList.add('flex');
}

function closeMedia() {
    document.getElementById('media-modal').classList.remove('flex');
    document.getElementById('media-modal').classList.add('hidden');
    document.getElementById('media-container').innerHTML = '';
}

// PDF Viewer
let pdfDoc = null, pageNum = 1, pageRendering = false, pageNumPending = null, scale = 1.0, pdfCanvas, ctx;

async function openPdf(url, name) {
    const modal = document.getElementById('pdf-modal');
    document.getElementById('pdf-title').innerText = name;
    modal.classList.remove('hidden');
    modal.classList.add('flex');
    
    pdfCanvas = document.getElementById('pdf-canvas');
    ctx = pdfCanvas.getContext('2d');
    
    pdfjsLib.GlobalWorkerOptions.workerSrc = 'https://cdnjs.cloudflare.com/ajax/libs/pdf.js/3.11.174/pdf.worker.min.js';
    
    try {
        pdfDoc = await pdfjsLib.getDocument(url).promise;
        document.getElementById('pdf-page-count').innerText = pdfDoc.numPages;
        pageNum = 1;
        scale = 1.0;
        updateZoomLabel();
        renderPage(pageNum);
    } catch (e) {
        showToast('Error loading PDF', 'error');
    }
}

function renderPage(num) {
    pageRendering = true;
    pdfDoc.getPage(num).then(function(page) {
        const viewport = page.getViewport({scale: scale});
        pdfCanvas.height = viewport.height;
        pdfCanvas.width = viewport.width;

        const renderContext = { canvasContext: ctx, viewport: viewport };
        const renderTask = page.render(renderContext);

        renderTask.promise.then(function() {
            pageRendering = false;
            if (pageNumPending !== null) {
                renderPage(pageNumPending);
                pageNumPending = null;
            }
        });
    });
    document.getElementById('pdf-page-num').innerText = num;
}

function queueRenderPage(num) {
    if (pageRendering) {
        pageNumPending = num;
    } else {
        renderPage(num);
    }
}

document.getElementById('pdf-prev').addEventListener('click', () => {
    if (pageNum <= 1) return;
    pageNum--;
    queueRenderPage(pageNum);
});

document.getElementById('pdf-next').addEventListener('click', () => {
    if (pageNum >= pdfDoc.numPages) return;
    pageNum++;
    queueRenderPage(pageNum);
});

document.getElementById('pdf-zoom-in').addEventListener('click', () => {
    scale += 0.25;
    updateZoomLabel();
    queueRenderPage(pageNum);
});

document.getElementById('pdf-zoom-out').addEventListener('click', () => {
    if (scale <= 0.5) return;
    scale -= 0.25;
    updateZoomLabel();
    queueRenderPage(pageNum);
});

function updateZoomLabel() {
    document.getElementById('pdf-zoom-val').innerText = `${Math.round(scale * 100)}%`;
}

function closePdf() {
    document.getElementById('pdf-modal').classList.remove('flex');
    document.getElementById('pdf-modal').classList.add('hidden');
    pdfDoc = null;
    ctx.clearRect(0, 0, pdfCanvas.width, pdfCanvas.height);
}
