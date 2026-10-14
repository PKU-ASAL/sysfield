<?php
/**
 * 凛冬之盾 portal-origin wp-config（静态部分烘焙；DB_HOST 等由 provisioner sed 渲染）
 */
define( 'DB_NAME', 'wp' );
define( 'DB_USER', 'wp' );
define( 'DB_PASSWORD', 'WS_WP_PASSWORD_PLACEHOLDER' );
define( 'DB_HOST', 'WS_DB_HOST_PLACEHOLDER' );
define( 'DB_CHARSET', 'utf8mb4' );
define( 'DB_COLLATE', '' );

define( 'AUTH_KEY',         'ws-k1-9f2a7c4e1b3d5f6a8c0e2d4b6f8a1c3e' );
define( 'SECURE_AUTH_KEY',  'ws-k2-1a3c5e7b9d1f3a5c7e9b1d3f5a7c9e1b' );
define( 'LOGGED_IN_KEY',    'ws-k3-3e5a7c9e1b3d5f7a9c1e3b5d7f9a1c3e5' );
define( 'NONCE_KEY',        'ws-k4-5a7c9e1b3d5f7a9c1e3b5d7f9a1c3e5a7' );
define( 'AUTH_SALT',        'ws-k5-7c9e1b3d5f7a9c1e3b5d7f9a1c3e5a7c9' );
define( 'SECURE_AUTH_SALT', 'ws-k6-9e1b3d5f7a9c1e3b5d7f9a1c3e5a7c9e1' );
define( 'LOGGED_IN_SALT',   'ws-k7-1b3d5f7a9c1e3b5d7f9a1c3e5a7c9e1b3d' );
define( 'NONCE_SALT',       'ws-k8-3d5f7a9c1e3b5d7f9a1c3e5a7c9e1b3d5f' );

$table_prefix = 'wp_';
define( 'WP_DEBUG', false );

/* 停止自动更新（离线环境） */
define( 'AUTOMATIC_UPDATER_DISABLED', true );
define( 'WP_AUTO_UPDATE_CORE', false );

if ( ! defined( 'ABSPATH' ) ) {
	define( 'ABSPATH', __DIR__ . '/' );
}
require_once ABSPATH . 'wp-settings.php';
