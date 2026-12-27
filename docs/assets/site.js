(function () {
  var FALLBACK_VERSION = "0.7.4";
  var REPO = "freelxs/XsPlayer";
  var RELEASES = "https://github.com/" + REPO + "/releases";
  var LATEST_API = "https://api.github.com/repos/" + REPO + "/releases/latest";

  var fallbackAssets = {
    "macos-dmg": "XsPlayer-0.7.4-macos-universal.dmg",
    "macos-zip": "XsPlayer-0.7.4-macos-universal.zip",
    "macos-node-dmg": "XsPlayer-0.7.4-macos-universal-with-node.dmg",
    "macos-node-zip": "XsPlayer-0.7.4-macos-universal-with-node.zip",
    "windows-setup": "XsPlayer-0.7.4-windows-amd64-setup.exe",
    "windows-zip": "XsPlayer-0.7.4-windows-amd64.zip",
    "windows-node-setup": "XsPlayer-0.7.4-windows-amd64-with-node-setup.exe",
    "windows-node-zip": "XsPlayer-0.7.4-windows-amd64-with-node.zip",
    "linux-deb": "xsplayer_0.7.4_amd64.deb",
    "linux-rpm": "xsplayer-0.7.4-1.x86_64.rpm",
    "linux-tar": "xsplayer-0.7.4-linux-amd64.tar.gz",
    checksums: "SHA256SUMS"
  };

  function $(sel, root) {
    return (root || document).querySelector(sel);
  }

  function $all(sel, root) {
    return Array.prototype.slice.call((root || document).querySelectorAll(sel));
  }

  function downloadUrl(version, name) {
    return RELEASES + "/download/v" + version + "/" + name;
  }

  function setText(sel, text) {
    $all(sel).forEach(function (el) {
      el.textContent = text;
    });
  }

  function applyRelease(version, assetsByKey, sourceLabel) {
    setText("[data-version]", "v" + version);
    setText("[data-release-status]", sourceLabel);

    Object.keys(fallbackAssets).forEach(function (key) {
      var name = (assetsByKey && assetsByKey[key]) || fallbackAssets[key].replace(/0\.7\.4/g, version);
      $all('[data-asset="' + key + '"]').forEach(function (el) {
        if (el.tagName === "A") {
          el.href = downloadUrl(version, name);
        }
        var nameEl = el.querySelector("[data-asset-name]");
        if (nameEl) nameEl.textContent = name;
        if (el.hasAttribute("data-asset-name")) el.textContent = name;
      });
    });

    $all("[data-deb-cmd]").forEach(function (el) {
      var deb = (assetsByKey && assetsByKey["linux-deb"]) || ("xsplayer_" + version + "_amd64.deb");
      el.textContent = "sudo apt install ./" + deb;
    });
  }

  function matchAsset(assets, testers) {
    for (var i = 0; i < testers.length; i++) {
      for (var j = 0; j < assets.length; j++) {
        if (testers[i](assets[j].name)) return assets[j].name;
      }
    }
    return null;
  }

  function mapAssets(assets) {
    return {
      "macos-dmg": matchAsset(assets, [function (n) { return /macos-universal\.dmg$/.test(n) && n.indexOf("with-node") === -1; }]),
      "macos-zip": matchAsset(assets, [function (n) { return /macos-universal\.zip$/.test(n) && n.indexOf("with-node") === -1; }]),
      "macos-node-dmg": matchAsset(assets, [function (n) { return /macos-universal-with-node\.dmg$/.test(n); }]),
      "macos-node-zip": matchAsset(assets, [function (n) { return /macos-universal-with-node\.zip$/.test(n); }]),
      "windows-setup": matchAsset(assets, [function (n) { return /windows-amd64-setup\.exe$/.test(n) && n.indexOf("with-node") === -1; }]),
      "windows-zip": matchAsset(assets, [function (n) { return /windows-amd64\.zip$/.test(n) && n.indexOf("with-node") === -1; }]),
      "windows-node-setup": matchAsset(assets, [function (n) { return /windows-amd64-with-node-setup\.exe$/.test(n); }]),
      "windows-node-zip": matchAsset(assets, [function (n) { return /windows-amd64-with-node\.zip$/.test(n); }]),
      "linux-deb": matchAsset(assets, [function (n) { return /_amd64\.deb$/.test(n); }]),
      "linux-rpm": matchAsset(assets, [function (n) { return /\.rpm$/.test(n); }]),
      "linux-tar": matchAsset(assets, [function (n) { return /linux-amd64\.tar\.gz$/.test(n) && n.indexOf("xsplayer-") === 0; }]),
      checksums: matchAsset(assets, [function (n) { return n === "SHA256SUMS"; }])
    };
  }

  function detectPlatform() {
    var ua = navigator.userAgent || "";
    var platform = navigator.platform || "";
    if (/Windows/i.test(ua) || /Win/i.test(platform)) return "windows";
    if (/Mac/i.test(ua) || /Mac/i.test(platform)) return "macos";
    if (/Linux/i.test(ua) || /Linux/i.test(platform)) return "linux";
    return "macos";
  }

  function activateTab(id) {
    $all(".tab").forEach(function (tab) {
      var on = tab.getAttribute("data-tab") === id;
      tab.setAttribute("aria-selected", on ? "true" : "false");
    });
    $all(".panel").forEach(function (panel) {
      panel.classList.toggle("is-active", panel.getAttribute("data-panel") === id);
    });
  }

  function setupNav() {
    var nav = $(".site-nav");
    var toggle = $(".nav-toggle");
    window.addEventListener("scroll", function () {
      nav.classList.toggle("is-scrolled", window.scrollY > 8);
    }, { passive: true });
    if (toggle) {
      toggle.addEventListener("click", function () {
        var open = nav.classList.toggle("is-open");
        toggle.setAttribute("aria-expanded", open ? "true" : "false");
      });
    }
    $all(".nav-links a, .nav-actions a").forEach(function (link) {
      link.addEventListener("click", function () {
        var tab = link.getAttribute("data-open-tab");
        if (tab) activateTab(tab);
        nav.classList.remove("is-open");
        if (toggle) toggle.setAttribute("aria-expanded", "false");
      });
    });
  }

  function setupTabs() {
    $all(".tab").forEach(function (tab) {
      tab.addEventListener("click", function () {
        activateTab(tab.getAttribute("data-tab"));
      });
    });
    activateTab(detectPlatform());
    if (location.hash === "#docker") activateTab("docker");
  }

  function setupLightbox() {
    var dialog = $("#lightbox");
    if (!dialog || typeof dialog.showModal !== "function") return;
    var image = $("img", dialog);
    var caption = $("p", dialog);
    $all("[data-shot]").forEach(function (btn) {
      btn.addEventListener("click", function () {
        image.src = btn.getAttribute("data-shot");
        image.alt = btn.getAttribute("data-alt") || "";
        caption.textContent = btn.getAttribute("data-alt") || "";
        dialog.showModal();
      });
    });
    $(".lightbox-close", dialog).addEventListener("click", function () {
      dialog.close();
    });
    dialog.addEventListener("click", function (event) {
      if (event.target === dialog) dialog.close();
    });
  }

  function setupCopy() {
    $all("[data-copy]").forEach(function (btn) {
      btn.addEventListener("click", function () {
        var target = document.getElementById(btn.getAttribute("data-copy"));
        if (!target) return;
        var text = target.textContent;
        var done = function () {
          btn.textContent = "已复制";
          setTimeout(function () { btn.textContent = "复制"; }, 1400);
        };
        if (navigator.clipboard && navigator.clipboard.writeText) {
          navigator.clipboard.writeText(text).then(done).catch(function () {});
        }
      });
    });
  }

  function loadRelease() {
    applyRelease(FALLBACK_VERSION, fallbackAssets, "未能读取 GitHub Releases，当前显示仓库已知版本 v0.7.4。");
    fetch(LATEST_API, { headers: { Accept: "application/vnd.github+json" } })
      .then(function (res) {
        if (!res.ok) throw new Error("release http " + res.status);
        return res.json();
      })
      .then(function (data) {
        var tag = String(data.tag_name || "").replace(/^v/, "");
        if (!tag) throw new Error("missing tag");
        applyRelease(tag, mapAssets(data.assets || []), "已从 GitHub Releases 读取最新版本。");
      })
      .catch(function () {
        applyRelease(FALLBACK_VERSION, fallbackAssets, "GitHub API 不可用或已限流，已回退到 v0.7.4 与 Releases 页面。");
      });
  }

  document.addEventListener("DOMContentLoaded", function () {
    setupNav();
    setupTabs();
    setupLightbox();
    setupCopy();
    loadRelease();
  });
})();
