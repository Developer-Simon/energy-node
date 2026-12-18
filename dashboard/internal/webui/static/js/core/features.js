// Feature list of this node. The server writes the names of all features the
// install form offers into data-features on <body>. Both helpers read it on
// every call, so a script loaded early still sees the current list.
(function () {
  'use strict';

  function featureNames() {
    var raw = (document.body && document.body.dataset.features) || '';
    return raw.split(',').filter(Boolean);
  }

  window.hasFeature = function (name) {
    return featureNames().indexOf(name) !== -1;
  };

  // apiIf returns the path when the feature is offered, otherwise null, so a
  // caller can skip the request for a feature the node does not have.
  window.apiIf = function (feature, path) {
    return window.hasFeature(feature) ? path : null;
  };
})();
